package compose

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kronael/arizuko/settings"
	"github.com/kronael/arizuko/store/secrets"
	"github.com/kronael/arizuko/substrate"
	"gopkg.in/yaml.v3"
)

func TestSettingsVariantEnv(t *testing.T) {
	dir := seed(t, "SLACK_BOT_TOKEN=base\nSLACK_BOT_TOKEN_WORK=variant\nSLACK_SIGNING_SECRET=base-signing\nSLACK_SIGNING_SECRET_WORK=\n")
	installAdapters(t, dir, "slakd")
	if strings.Contains(gen(t, dir), "DAEMON_SETTINGS_VARIANTS:") {
		t.Fatal("dashd received a variant list with no installed variants")
	}
	installAdapters(t, dir, "slakd-work")
	rendered := gen(t, dir)
	var config struct {
		Services map[string]struct{ Environment map[string]string }
	}
	if err := yaml.Unmarshal([]byte(rendered), &config); err != nil {
		t.Fatal(err)
	}
	if config.Services["dashd"].Environment["DAEMON_SETTINGS_VARIANTS"] != "slakd-work" {
		t.Fatal("dashd did not receive the installed variant")
	}
	env := envLines(read(t, dir, "env/slakd-work.env"))
	if env["SLACK_BOT_TOKEN"] != "variant" || env["SLACK_SIGNING_SECRET"] != "base-signing" {
		t.Fatal("variant env did not use the nonempty suffix and fall back for the empty suffix")
	}
}

func TestDaemonEnvDelivery(t *testing.T) {
	// Standalone listeners and fake backends need addresses outside Compose.
	local := map[string]string{
		"authd/LISTEN_ADDR":    "standalone HTTP listener",
		"routd/LISTEN_ADDR":    "standalone HTTP listener",
		"runed/LISTEN_ADDR":    "standalone HTTP listener",
		"proxyd/PROXYD_LISTEN": "standalone proxy listener",
		"webd/WEBD_LISTEN":     "standalone web listener",
		"webd/WEBD_URL":        "local web service",
		"webd/PROXYD_URL":      "local proxy service",
		"dashd/PROXYD_URL":     "local proxy service",
		"dashd/ROUTER_URL":     "local router service",
		"dashd/ONBOD_URL":      "local onboarding service",
		"dashd/RUNED_URL":      "local runtime service",
		"routd/RUNED_URL":      "local runtime service",
		"gitd/GITHUB_API_URL":  "fake GitHub API",
	}

	var input strings.Builder
	seedKey := func(key string) { input.WriteString(key + "=fixture\n") }
	for _, key := range commonKeys {
		if !slices.Contains([]string{"API_PORT", "DYNAMODB_URL", "STORE_CA", "AWS_REGION"}, key) {
			seedKey(key)
		}
	}
	for daemon, keys := range daemonKeys {
		if foreignImages[daemon] {
			continue
		}
		for _, key := range keys {
			seedKey(key)
		}
	}
	for _, def := range settings.Definitions("") {
		seedKey(def.Key)
	}
	for key := range secrets.EnvProfileKeys {
		seedKey(key)
	}
	for _, key := range secrets.SharedShellKeys {
		seedKey(key)
	}
	dir := seed(t, input.String())

	type serviceEnv struct {
		Entrypoint  []string
		Environment map[string]any
		EnvFile     []string `yaml:"env_file"`
	}
	var rendered struct{ Services map[string]serviceEnv }
	fragmentServices := map[string]bool{}
	paths, err := filepath.Glob(filepath.Join(templateServices, "*", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".yml")
		if filepath.Base(filepath.Dir(path)) != name {
			continue
		}
		write(t, dir, "services/"+name+".yml", read(t, "", path))
	}
	if err := yaml.Unmarshal([]byte(gen(t, dir)), &rendered); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".yml")
		if filepath.Base(filepath.Dir(path)) != name {
			continue
		}
		var fragment struct{ Services map[string]serviceEnv }
		if err := yaml.Unmarshal([]byte(read(t, dir, "services/"+name+".yml")), &fragment); err != nil {
			t.Fatal(err)
		}
		for service, config := range fragment.Services {
			rendered.Services[service] = config
			fragmentServices[service] = true
		}
	}

	shared := map[string]bool{}
	var coreReads, channelReads map[string]bool
	for _, pkg := range []string{"chanlib", "core", "objstore/dynstore", "obs", "theme"} {
		keys, _, _ := envReaders(t, pkg)
		for key := range keys {
			shared[key] = true
		}
		switch pkg {
		case "core":
			coreReads = keys
		case "chanlib":
			channelReads = keys
		}
	}
	// The Go runtime reads TZ. The OTLP exporter reads its protocol and headers.
	for _, key := range []string{"TZ", "OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_EXPORTER_OTLP_HEADERS", "OTEL_RESOURCE_ATTRIBUTES"} {
		shared[key] = true
	}
	checked := map[string]bool{}
	for name, svc := range rendered.Services {
		daemon, _, _ := variantOf(name)
		if len(svc.Entrypoint) != 1 || svc.Entrypoint[0] != daemon || daemon == "whapd" || daemon == "davd" {
			continue
		}
		readers, calls, settingReads := envReaders(t, daemon)
		if len(readers) == 0 {
			t.Errorf("%s has no Go env readers", daemon)
			continue
		}
		checked[daemon] = true
		if calls["chanlib.Run"] {
			for key := range channelReads {
				readers[key] = true
			}
		}
		delivered := map[string]bool{}
		for key := range svc.Environment {
			delivered[key] = true
		}
		for _, path := range svc.EnvFile {
			if fragmentServices[name] {
				path = filepath.Join("services", path)
			}
			for key := range envLines(read(t, dir, path)) {
				delivered[key] = true
			}
		}
		for key := range readers {
			if !delivered[key] && local[daemon+"/"+key] == "" {
				t.Errorf("%s reads %s but Compose does not deliver it", name, key)
			}
		}
		for key := range delivered {
			coreConfig := calls["core.LoadConfig"] && coreReads[key]
			common := slices.Contains(commonKeys, key) && shared[key]
			if !readers[key] && !coreConfig && !common {
				t.Errorf("Compose delivers %s to %s but it has no reader", key, name)
			}
		}
		if settings.ServiceKind(daemon) != "" {
			for key := range settingReads {
				if _, err := settings.Lookup(daemon, key); err != nil {
					t.Errorf("%s reads undeclared setting %s", daemon, key)
				}
			}
		}
		for _, def := range settings.Definitions(daemon) {
			if !settingReads[def.Key] {
				t.Errorf("%s declares %s but it has no reader", daemon, def.Key)
			}
			if !delivered[def.Key] {
				t.Errorf("%s declares %s but Compose does not deliver it", daemon, def.Key)
			}
		}
	}
	for _, def := range settings.Definitions("") {
		if !checked[def.Daemon] {
			t.Errorf("%s declares %s without a Compose service", def.Daemon, def.Key)
		}
	}
	if len(checked) == 0 {
		t.Fatal("no Go daemons in Compose")
	}
}

func envReaders(t *testing.T, pkg string) (map[string]bool, map[string]bool, map[string]bool) {
	t.Helper()
	root := filepath.Join("..", pkg)
	var files []*ast.File
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "testdata" || entry.Name() == "dyntest" ||
				(filepath.Dir(path) == filepath.Join(root, "cmd") && entry.Name() != pkg) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err == nil {
			files = append(files, file)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	keys := map[string]bool{}
	settingReads := map[string]bool{}
	calls := map[string]bool{}
	constants := map[string]string{"substrate.SelectionEnv": substrate.SelectionEnv}
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			decl, ok := node.(*ast.GenDecl)
			if ok && decl.Tok == token.CONST {
				for _, spec := range decl.Specs {
					values := spec.(*ast.ValueSpec)
					for i, value := range values.Values {
						if key := envLiteral(value); key != "" {
							constants[values.Names[i].Name] = key
						}
					}
				}
			}
			return true
		})
	}
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			if loop, ok := node.(*ast.RangeStmt); ok {
				switch envExprName(loop.X) {
				case "secrets.EnvProfileKeys":
					if readsRangeEnv(loop, loop.Key) {
						for key := range secrets.EnvProfileKeys {
							keys[key] = true
						}
					}
				case "secrets.SharedShellKeys":
					if readsRangeEnv(loop, loop.Value) {
						for _, key := range secrets.SharedShellKeys {
							keys[key] = true
						}
					}
				}
			}
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := envExprName(call.Fun)
			calls[name] = true
			if len(call.Args) == 0 {
				return true
			}
			if name == "surrogate.NewEngine" {
				// The engine builds env names from the provider name.
				provider := map[string]string{"dashd": "GITHUB", "routd": "GITHUB", "emaid": "GOOGLE"}[pkg]
				if provider != "" {
					keys["SURROGATE_"+provider+"_CLIENT_ID"] = true
					keys["SURROGATE_"+provider+"_CLIENT_SECRET"] = true
				}
			}
			if !slices.Contains([]string{"os.Getenv", "os.LookupEnv", "EnvOr", "EnvInt", "DurOr",
				"core.EnvOr", "core.EnvInt", "core.DurOr", "chanlib.MustEnv", "chanlib.EnvDur", "backendURL", "getenv", "lookup"}, name) {
				return true
			}
			key := envLiteral(call.Args[0])
			if key == "" {
				key = constants[envExprName(call.Args[0])]
			}
			if key != "" {
				keys[key] = true
				if name == "lookup" || name == "getenv" {
					settingReads[key] = true
				}
			}
			return true
		})
	}
	return keys, calls, settingReads
}

func readsRangeEnv(loop *ast.RangeStmt, index ast.Expr) bool {
	found := false
	ast.Inspect(loop.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if ok && envExprName(call.Fun) == "os.Getenv" && len(call.Args) == 1 &&
			envExprName(call.Args[0]) == envExprName(index) {
			found = true
		}
		return !found
	})
	return found
}

func envLiteral(expr ast.Expr) string {
	if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		value, _ := strconv.Unquote(lit.Value)
		return value
	}
	return ""
}

func envExprName(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.SelectorExpr:
		return envExprName(expr.X) + "." + expr.Sel.Name
	}
	return ""
}
