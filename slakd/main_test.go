package main

import (
	"github.com/kronael/arizuko/settings"
	"os"
	"testing"
)

func TestLoadConfig_Defaults(t *testing.T) {
	os.Setenv("SLACK_BOT_TOKEN", "xoxb-test")
	os.Setenv("SLACK_SIGNING_SECRET", "shh")
	os.Setenv("ROUTER_URL", "http://gated:8080")
	os.Setenv("CHANNEL_NAME", "")
	os.Setenv("LISTEN_ADDR", "")
	os.Setenv("LISTEN_URL", "")
	os.Setenv("SLAKD_USERS_CACHE_TTL", "")
	defer func() {
		for _, k := range []string{"SLACK_BOT_TOKEN", "SLACK_SIGNING_SECRET", "ROUTER_URL"} {
			os.Unsetenv(k)
		}
	}()
	lookup, _ := (settings.Runtime{}).Resolve("slakd", os.LookupEnv)
	cfg := loadConfig(lookup)
	if cfg.Name != "slack" {
		t.Errorf("name = %q", cfg.Name)
	}
	if cfg.BotToken != "xoxb-test" {
		t.Errorf("token = %q", cfg.BotToken)
	}
	if cfg.SigningSecret != "shh" {
		t.Errorf("signing secret = %q", cfg.SigningSecret)
	}
	if cfg.ListenAddr != ":8080" {
		t.Errorf("addr = %q", cfg.ListenAddr)
	}
	if cfg.CacheTTL.Seconds() != 900 {
		t.Errorf("cache ttl = %v", cfg.CacheTTL)
	}
}
