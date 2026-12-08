package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestConcurrencyCapReadsOneEnvVar(t *testing.T) {
	for path, use := range map[string]string{
		"main.go":                   `MaxAgents:\s*cfg\.MaxAgents\b`,
		"../../../runed/manager.go": `cfg\.MaxAgents\b`,
	} {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(use).Match(source) {
			t.Fatalf("%s does not use the configured agent cap", path)
		}
	}

	runedCfg, err := os.ReadFile("../../../core/config.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(runedCfg), `EnvInt("MAX_CONCURRENT_AGENTS", 5)`) {
		t.Fatal("core.LoadConfig does not read MAX_CONCURRENT_AGENTS")
	}
}
