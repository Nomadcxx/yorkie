package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An environment variable wins over the file, and Load records the variable
// and the value the file held, so a save writes the file's own value back
// and the environment's secret never reaches config.toml.
func TestLoadRecordsEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	clearEnv(t)
	path := filepath.Join(dir, "yorkie", "config.toml")
	body := "[downloaders.sabnzbd]\nurl = \"http://localhost:9999\"\napi_key = \"file-key-xyz\"\n"
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SABNZBD_API_KEY", "env-secret-abc")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SABnzbdAPIKey != "env-secret-abc" {
		t.Fatalf("SABnzbdAPIKey = %q, want the environment value", cfg.SABnzbdAPIKey)
	}
	o, ok := cfg.EnvOverrides["downloaders.sabnzbd.api_key"]
	if !ok || o.Var != "SABNZBD_API_KEY" || o.FileValue != "file-key-xyz" {
		t.Fatalf("EnvOverrides[downloaders.sabnzbd.api_key] = %+v (present %v), want SABNZBD_API_KEY with the file value", o, ok)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "env-secret-abc") {
		t.Fatal("Save wrote the environment secret into config.toml")
	}
	if !strings.Contains(string(data), "file-key-xyz") {
		t.Fatalf("Save dropped the file's own key:\n%s", data)
	}
	if cfg.SABnzbdAPIKey != "env-secret-abc" {
		t.Fatal("Save changed the live configuration instead of only the file copy")
	}
}

// LoadEnv records overrides the same way: the .env file's values are the
// file values, the process environment wins in memory, and a later save
// writes the file's own values.
func TestLoadEnvRecordsEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	clearEnv(t)
	envPath := filepath.Join(dir, "custom.env")
	body := "SABNZBD_URL=http://localhost:9999\n" +
		"SABNZBD_API_KEY=file-key-xyz\n" +
		"YORKIE_COVER_PROTOCOL=kitty\n" +
		"ALTHUB_URL=https://file.althub.invalid\n" +
		"ALTHUB_API_KEY=file-alt-key\n"
	if err := os.WriteFile(envPath, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SABNZBD_API_KEY", "env-secret-abc")
	t.Setenv("YORKIE_COVER_PROTOCOL", "none")
	t.Setenv("ALTHUB_URL", "https://env.althub.invalid")
	cfg, err := LoadEnv(envPath)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]EnvOverride{
		"downloaders.sabnzbd.api_key": {Var: "SABNZBD_API_KEY", FileValue: "file-key-xyz"},
		"display.covers":              {Var: "YORKIE_COVER_PROTOCOL", FileValue: "kitty"},
		"indexers.althub.url":         {Var: "ALTHUB_URL", FileValue: "https://file.althub.invalid"},
	} {
		if got := cfg.EnvOverrides[key]; got != want {
			t.Fatalf("EnvOverrides[%s] = %+v, want %+v", key, got, want)
		}
	}
	if _, ok := cfg.EnvOverrides["indexers.althub.api_key"]; ok {
		t.Fatal("an unset variable was recorded as an override")
	}
	if cfg.SABnzbdAPIKey != "env-secret-abc" || cfg.CoverProtocol != CoverNone {
		t.Fatal("the environment did not win over the file in memory")
	}
	cfg.Path = filepath.Join(dir, "yorkie", "config.toml")
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, secret := range []string{"env-secret-abc", "env.althub.invalid", `covers = "none"`} {
		if strings.Contains(text, secret) {
			t.Fatalf("Save wrote the environment value %q into config.toml", secret)
		}
	}
	for _, want := range []string{"file-key-xyz", "https://file.althub.invalid", `covers = "kitty"`, "file-alt-key"} {
		if !strings.Contains(text, want) {
			t.Fatalf("Save dropped the file value %q:\n%s", want, text)
		}
	}
}

func TestEnvAbookAPIKeyOverride(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	path := filepath.Join(dir, "yorkie", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[sources.abooklink]\nurl = \"https://abook.link/\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ABOOKLINK_API_KEY", "abook_ENV")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AbookAPIKey != "abook_ENV" || !cfg.AbookEnabled() {
		t.Fatalf("AbookAPIKey=%q enabled=%t", cfg.AbookAPIKey, cfg.AbookEnabled())
	}
	if o, ok := cfg.EnvOverrides["sources.abooklink.api_key"]; !ok || o.Var != "ABOOKLINK_API_KEY" {
		t.Fatalf("EnvOverrides[sources.abooklink.api_key] = %+v (ok=%t)", o, ok)
	}
}
