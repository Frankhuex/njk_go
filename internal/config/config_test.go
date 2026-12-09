package config

import (
	"os"
	"testing"
)

func TestLoadUsesEnvOverrideForDBUser(t *testing.T) {
	previous := os.Getenv("DB_USER")
	t.Cleanup(func() {
		if previous == "" {
			_ = os.Unsetenv("DB_USER")
			return
		}
		_ = os.Setenv("DB_USER", previous)
	})

	if err := os.Setenv("DB_USER", "postgres"); err != nil {
		t.Fatalf("setenv failed: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if cfg.DBUser != "postgres" {
		t.Fatalf("unexpected db user: %s", cfg.DBUser)
	}
}

func TestLoadIncludesDefaultBannedUserID(t *testing.T) {
	previous := os.Getenv("BANNED_USER_IDS")
	t.Cleanup(func() {
		if previous == "" {
			_ = os.Unsetenv("BANNED_USER_IDS")
			return
		}
		_ = os.Setenv("BANNED_USER_IDS", previous)
	})

	if err := os.Unsetenv("BANNED_USER_IDS"); err != nil {
		t.Fatalf("unsetenv failed: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if len(cfg.BannedUserIDs) != 0 {
		t.Fatal("expected default banned user ids to be empty")
	}
}

func TestLoadUsesEmptyDefaultsForBotAndGroupConfig(t *testing.T) {
	keys := []string{"BOT_USER_ID", "BOT_NICKNAME", "BANNED_USER_IDS", "WS_ADDR"}
	previous := map[string]string{}
	for _, key := range keys {
		previous[key] = os.Getenv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unsetenv %s failed: %v", key, err)
		}
	}
	t.Cleanup(func() {
		for _, key := range keys {
			if previous[key] == "" {
				_ = os.Unsetenv(key)
				continue
			}
			_ = os.Setenv(key, previous[key])
		}
	})

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if cfg.ListenAddr != ":11003" {
		t.Fatalf("unexpected listen addr: %s", cfg.ListenAddr)
	}
	if cfg.BotUserID != "" {
		t.Fatalf("expected empty bot user id, got: %s", cfg.BotUserID)
	}
	if cfg.BotNickname != "你居垦" {
		t.Fatalf("expected default bot nickname, got: %s", cfg.BotNickname)
	}
	if len(cfg.BannedUserIDs) != 0 {
		t.Fatal("expected empty banned user ids")
	}
}

func TestLoadParsesProbabilityZeroGroupIDs(t *testing.T) {
	t.Setenv("PROBABILITY_ZERO_GROUP_IDS", "111111, 222222")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if len(cfg.ProbabilityZeroGroupIDs) != 2 {
		t.Fatalf("expected 2 group ids, got: %v", cfg.ProbabilityZeroGroupIDs)
	}
	for _, id := range []string{"111111", "222222"} {
		if _, ok := cfg.ProbabilityZeroGroupIDs[id]; !ok {
			t.Fatalf("expected group id %s in set", id)
		}
	}
}

func TestNormalizeListenAddr(t *testing.T) {
	cases := map[string]string{
		"":             ":11003",
		"11003":        ":11003",
		":11003":       ":11003",
		"127.0.0.1:80": "127.0.0.1:80",
	}
	for input, want := range cases {
		if got := normalizeListenAddr(input); got != want {
			t.Fatalf("normalizeListenAddr(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestLoadUsesDefaultMyURL(t *testing.T) {
	previous := os.Getenv("MY_URL")
	t.Cleanup(func() {
		if previous == "" {
			_ = os.Unsetenv("MY_URL")
			return
		}
		_ = os.Setenv("MY_URL", previous)
	})

	if err := os.Unsetenv("MY_URL"); err != nil {
		t.Fatalf("unsetenv failed: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if cfg.MyURL != "http://localhost:11003" {
		t.Fatalf("unexpected my url: %s", cfg.MyURL)
	}
}

func TestLoadUsesDefaultIPURL(t *testing.T) {
	previous := os.Getenv("IP_URL")
	t.Cleanup(func() {
		if previous == "" {
			_ = os.Unsetenv("IP_URL")
			return
		}
		_ = os.Setenv("IP_URL", previous)
	})

	if err := os.Unsetenv("IP_URL"); err != nil {
		t.Fatalf("unsetenv failed: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if cfg.IPURL != "http://localhost:30000/api/ip" {
		t.Fatalf("unexpected ip url: %s", cfg.IPURL)
	}
}

func TestLoadUsesIPURLFromEnv(t *testing.T) {
	t.Setenv("IP_URL", "http://127.0.0.1:30000/api/ip")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if cfg.IPURL != "http://127.0.0.1:30000/api/ip" {
		t.Fatalf("unexpected ip url: %s", cfg.IPURL)
	}
}

func TestLoadTrimsTrailingSlashFromMyURL(t *testing.T) {
	previous := os.Getenv("MY_URL")
	t.Cleanup(func() {
		if previous == "" {
			_ = os.Unsetenv("MY_URL")
			return
		}
		_ = os.Setenv("MY_URL", previous)
	})

	if err := os.Setenv("MY_URL", "http://localhost:11003/"); err != nil {
		t.Fatalf("setenv failed: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if cfg.MyURL != "http://localhost:11003" {
		t.Fatalf("unexpected my url: %s", cfg.MyURL)
	}
}
