package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

func TestConfigSecretInput(t *testing.T) {
	const canary = "settings-secret-canary"
	args := []string{"set", "emaid", "EMAIL_PASSWORD"}
	value, err := configValue(args, strings.NewReader(canary+"\r\n"))
	if err != nil || value == nil || *value != canary {
		t.Fatal("config did not read the secret from stdin")
	}
	for _, argv := range [][]string{{canary}, {"-i", canary}, {"--", canary}} {
		value, err := configValue(append(args, argv...), strings.NewReader(""))
		if err == nil || value != nil || strings.Contains(err.Error(), canary) {
			t.Fatal("config accepted or echoed a secret argument")
		}
	}
}

func TestConfigUsesStoreWithoutDaemons(t *testing.T) {
	t.Setenv("SECRETS_KEY", "settings-test-key")
	ctx := t.Context()
	driver, err := store.Handle(schema.OwnerAuthd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		items, err := driver.Entities(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		for _, entity := range items {
			if err := driver.DropEntity(ctx, entity); err != nil {
				t.Error(err)
			}
		}
	})

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "services"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "services", "emaid-alt.yml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("EMAIL_TRUSTED_AUTHSERV_ALT=mx.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const canary = "settings-secret-canary"
	for _, tc := range []struct {
		args        []string
		input, want string
	}{
		{[]string{"set", "emaid-alt", "EMAIL_PASSWORD"}, canary, ""},
		{[]string{"set", "emaid-alt", "EMAIL_TRUSTED_AUTHSERV", "filter.example"}, "", ""},
		{[]string{"list", "emaid-alt"}, "", "set"},
		{[]string{"get", "emaid-alt", "EMAIL_TRUSTED_AUTHSERV"}, "", "filter.example"},
		{[]string{"unset", "emaid-alt", "EMAIL_TRUSTED_AUTHSERV"}, "", ""},
		{[]string{"get", "emaid-alt", "EMAIL_TRUSTED_AUTHSERV"}, "", "mx.example"},
	} {
		out := new(bytes.Buffer)
		value, err := configValue(tc.args, strings.NewReader(tc.input))
		if err != nil {
			t.Fatal(err)
		}
		if err := runConfig(ctx, dir, tc.args, value, out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), canary) {
			t.Fatalf("unexpected config %s output", tc.args[0])
		}
	}
}
