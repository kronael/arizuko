package compose

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kronael/arizuko/settings"
	"github.com/kronael/arizuko/store/secrets"
)

func TestSettingsEnvDelivery(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "env"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, key := range commonKeys {
		env[key] = "base-" + key
	}
	for key := range secrets.EnvProfileKeys {
		env[key] = "base-" + key
	}
	for _, key := range secrets.SharedShellKeys {
		env[key] = "base-" + key
	}
	var services []string
	for daemon, keys := range daemonKeys {
		services = append(services, daemon)
		for _, key := range keys {
			env[key] = "base-" + key
			env[variantKey(key, "second")] = "second-" + key
		}
	}
	for _, def := range settings.Definitions("") {
		env[def.Key] = "base-" + def.Key
		env[variantKey(def.Key, "second")] = "second-" + def.Key
	}
	for _, daemon := range []string{"teled", "discd", "slakd", "emaid"} {
		services = append(services, daemon+"-second")
	}
	if err := writeEnvFiles(dir, env, nil, services); err != nil {
		t.Fatal(err)
	}

	added := map[string][]string{
		"authd":  {"SECRETS_KEY"},
		"dashd":  {"AUTH_BASE_URL"},
		"proxyd": {"TRUSTED_PROXIES"},
	}

	sort.Strings(services)
	var baseline strings.Builder
	for _, service := range services {
		file, err := os.ReadFile(filepath.Join(dir, envFileName(service)))
		if err != nil {
			t.Fatal(err)
		}
		name, _, variant := variantOf(service)
		if !variant {
			name = service
		}
		text := string(file)
		prefix := "base-"
		if variant {
			prefix = "second-"
		}
		values := envLines(text)
		for _, def := range settings.Definitions(name) {
			if values[def.Key] != prefix+def.Key {
				t.Errorf("%s does not receive its %s value", service, def.Key)
			}
		}
		for _, key := range added[name] {
			line := key + "=" + prefix + key + "\n"
			if !strings.Contains(text, line) {
				t.Errorf("%s is missing %s", service, key)
			}
			text = strings.Replace(text, line, "", 1)
		}
		baseline.WriteString(text)
	}
	const want = "650ce22d24d160908dffd753242320685b4e8fc20f4ec3013cb9af243289d5de"
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(baseline.String()))); got != want {
		t.Errorf("env files without the expected additions hash to %s, want %s", got, want)
	}
}
