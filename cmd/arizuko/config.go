package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/kronael/arizuko/compose"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/settings"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const configUsage = "arizuko config [-i instance] list [service] | get <service> <KEY> | set <service> <KEY> [VALUE] | unset <service> <KEY>"

func cmdConfig(args []string) {
	flags := flag.NewFlagSet("config", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var instance string
	flags.StringVar(&instance, "i", "", "instance")
	flags.StringVar(&instance, "instance", "", "instance")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			usage(flag.ErrHelp, configUsage)
		}
		usage(nil, configUsage)
	}
	args = flags.Args()
	if len(args) == 1 && wantsHelp(args) {
		usage(flag.ErrHelp, configUsage)
	}
	value, err := configValue(args, os.Stdin)
	if err != nil {
		usage(err, configUsage)
	}
	if instance == "" {
		defaults, err := instanceArgs(nil)
		if err != nil {
			die("Failed: select instance")
		}
		instance = defaults[0]
	}
	dir, err := instanceDir(instance)
	if err != nil {
		die("Failed: load instance configuration")
	}
	if err := runConfig(context.Background(), dir, args, value, os.Stdout); err != nil {
		die("Failed: %v", err)
	}
}

func configValue(args []string, input io.Reader) (*string, error) {
	if len(args) == 0 {
		return nil, errors.New("config action required")
	}
	switch args[0] {
	case "list":
		if len(args) <= 2 {
			return nil, nil
		}
	case "get", "unset":
		if len(args) == 3 {
			return nil, nil
		}
	case "set":
		if len(args) < 3 {
			break
		}
		def, err := settings.Lookup(args[1], args[2])
		if err != nil {
			return nil, err
		}
		if !def.Secret && len(args) == 4 {
			return &args[3], nil
		}
		if def.Secret {
			if len(args) != 3 {
				return nil, errors.New("secret values must come from stdin")
			}
			raw, err := io.ReadAll(io.LimitReader(input, settings.MaxValueBytes+3))
			if err != nil {
				return nil, errors.New("read secret from stdin failed")
			}
			value := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
			if len(value) > settings.MaxValueBytes {
				return nil, settings.ErrInvalid
			}
			return &value, nil
		}
	}
	return nil, errors.New("invalid config arguments")
}

func runConfig(ctx context.Context, dir string, args []string, value *string, output io.Writer) error {
	action := args[0]
	var services []string
	if len(args) >= 2 {
		service := args[1]
		daemon := settings.ServiceKind(service)
		if daemon == "" {
			return settings.ErrUnknown
		}
		if service != daemon {
			info, err := os.Stat(filepath.Join(dir, "services", service+".yml"))
			if err != nil || !info.Mode().IsRegular() {
				return settings.ErrUnknown
			}
		}
		services = []string{service}
	} else {
		services = configServices(dir)
	}
	env, err := core.ReadInstanceEnv(dir)
	if err != nil {
		return errors.New("read instance configuration failed")
	}
	driver, closeStore, err := store.OwnerDriver(schema.OwnerAuthd)
	if err != nil {
		return errors.New("open authd store failed")
	}
	defer closeStore() //nolint:errcheck // the served driver holds no pool
	if err := settings.Ensure(ctx, driver); err != nil {
		return errors.New("prepare settings storage failed")
	}
	db := store.NewOver(driver)
	db.SetSecretKeys(core.SecretKeyring(os.Getenv("SECRETS_KEY"))...)
	if action == "set" || action == "unset" {
		operator, err := user.Current()
		if err != nil {
			return errors.New("identify host operator failed")
		}
		return settings.Change(ctx, db.AsCLI(operator.Username), services[0], args[2], value)
	}

	writer := tabwriter.NewWriter(output, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(writer, "SERVICE\tKEY\tSOURCE\tVALUE\tHELP"); err != nil {
		return err
	}
	for _, service := range services {
		defs := settings.Definitions(service)
		if action == "get" {
			def, err := settings.Lookup(service, args[2])
			if err != nil {
				return err
			}
			defs = []settings.Definition{def}
		}
		snapshot, err := settings.Read(ctx, db, service)
		if err != nil {
			return err
		}
		for _, def := range defs {
			fallback := compose.ServiceEnvValue(env, service, def.Key)
			if fallback == "" {
				fallback = def.Default
			}
			view, err := snapshot.View(db, service, def, fallback)
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n",
				view.Service, view.Key, view.Source, view.Value, view.Help); err != nil {
				return err
			}
		}
	}
	return writer.Flush()
}

func configServices(dir string) []string {
	var services []string
	for _, def := range settings.Definitions("") {
		if !slices.Contains(services, def.Daemon) {
			services = append(services, def.Daemon)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "services"))
	if err != nil && !os.IsNotExist(err) {
		die("Failed: read installed services")
	}
	for _, entry := range entries {
		service, ok := strings.CutSuffix(entry.Name(), ".yml")
		daemon := settings.ServiceKind(service)
		if ok && !entry.IsDir() && daemon != "" && daemon != service {
			services = append(services, service)
		}
	}
	slices.Sort(services)
	return services
}
