package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, text string) string {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEasyNewsConfigRoundTrip(t *testing.T) {
	p := writeConfig(t, "[sources.easynews]\nusername = \"easy-user\"\npassword = \"easy-pass\"\n")
	cfg, err := Load(p)
	if err != nil || !cfg.EasyNewsEnabled() {
		t.Fatalf("load: %v", err)
	}
	if r := cfg.Redacted(); !strings.Contains(r, "EasyNews configured=true") || strings.Contains(r, "easy-user") || strings.Contains(r, "easy-pass") {
		t.Errorf("redacted: %s", r)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg, err = Load(p); err != nil || cfg.EasyNewsUsername != "easy-user" || cfg.EasyNewsPassword != "easy-pass" {
		t.Fatalf("after save: %v", err)
	}

	t.Setenv("EASYNEWS_PASSWORD", "from-env")
	if cfg, err = Load(p); err != nil || cfg.EasyNewsPassword != "from-env" || cfg.EnvOverrides["sources.easynews.password"].Var != "EASYNEWS_PASSWORD" {
		t.Fatalf("override: %v", err)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(p); strings.Contains(string(data), "from-env") || !strings.Contains(string(data), "easy-pass") {
		t.Error("save wrote the environment's password")
	}
}

func TestEasyNewsNeedsBoth(t *testing.T) {
	_, err := Load(writeConfig(t, "[sources.easynews]\nusername = \"easy-user\"\n"))
	if err == nil || !strings.Contains(err.Error(), "sources.easynews requires both username and password when using credentials") {
		t.Fatalf("half a login: %v", err)
	}
}

func TestExistingIndexerNamedEasynewsLoads(t *testing.T) {
	_, err := Load(writeConfig(t, "[[indexers]]\nname = \"easynews\"\nurl = \"https://indexer.example\"\napi_key = \"k\"\n"))
	if err != nil {
		t.Fatal(err)
	}
}

func TestNZBKingConfigRoundTrip(t *testing.T) {
	p := writeConfig(t, "[sources.nzbking]\nusername = \"king-user\"\npassword = \"king-pass\"\n")
	cfg, err := Load(p)
	if err != nil || !cfg.NZBKingEnabled() {
		t.Fatalf("load: %v", err)
	}
	if r := cfg.Redacted(); !strings.Contains(r, "NZBKing configured=true") || strings.Contains(r, "king-user") || strings.Contains(r, "king-pass") {
		t.Errorf("redacted: %s", r)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NZBKING_PASSWORD", "from-env")
	if cfg, err = Load(p); err != nil || cfg.NZBKingUsername != "king-user" || cfg.NZBKingPassword != "from-env" || cfg.EnvOverrides["sources.nzbking.password"].FileValue != "king-pass" {
		t.Fatalf("after save: %v", err)
	}
	t.Setenv("NZBKING_PASSWORD", "")
	if _, err := Load(writeConfig(t, "[sources.nzbking]\nusername = \"king-user\"\n")); err == nil {
		t.Error("half a login loaded")
	}
}
