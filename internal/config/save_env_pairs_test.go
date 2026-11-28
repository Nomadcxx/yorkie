package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A config.toml may hold one half of a pair (a URL, a username) while the
// environment supplies the secret half. Save must accept it, because the
// effective configuration is valid, and must still write only the file's own
// values.
func TestSaveAcceptsPairsCompletedByEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name, body, envVar, envValue, key string
	}{
		{
			name:     "sabnzbd api key",
			body:     "[downloaders.sabnzbd]\nurl = \"http://localhost:9999\"\n",
			envVar:   "SABNZBD_API_KEY",
			envValue: "env-sab-key-123",
			key:      "downloaders.sabnzbd.api_key",
		},
		{
			name:     "qbittorrent password",
			body:     "[downloaders.qbittorrent]\nurl = \"http://localhost:8085\"\nusername = \"reader\"\n",
			envVar:   "QBITTORRENT_PASSWORD",
			envValue: "env-qbit-pass-456",
			key:      "downloaders.qbittorrent",
		},
		{
			name:     "audiobookshelf api key",
			body:     "[library.audiobookshelf]\nurl = \"http://localhost:13378\"\n",
			envVar:   "AUDIOBOOKSHELF_API_KEY",
			envValue: "env-abs-key-789",
			key:      "library.audiobookshelf.api_key",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			testEnv(t, dir)
			path := filepath.Join(dir, "yorkie", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv(tc.envVar, tc.envValue)
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := Save(cfg); err != nil {
				t.Fatalf("Save refused a configuration the environment completes: %v", err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), tc.envValue) {
				t.Fatal("Save wrote the environment value into config.toml")
			}

			again, err := Load(path)
			if err != nil {
				t.Fatalf("the saved file does not load with the same environment: %v", err)
			}
			if !reflect.DeepEqual(again, cfg) {
				t.Error("the saved file loads back to a different effective configuration")
			}

			if err := os.Unsetenv(tc.envVar); err != nil {
				t.Fatal(err)
			}
			_, err = Load(path)
			if err == nil {
				t.Fatal("the saved file loaded without the environment that completes it")
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Errorf("load error %q does not name %s", err, tc.key)
			}
			if strings.Contains(err.Error(), tc.envValue) {
				t.Error("load error quotes the environment value")
			}
		})
	}
}

// An exported YORKIE_COVER_PROTOCOL that the --env-file lacks leaves the file
// copy with no cover protocol; Save fills the default rather than refusing.
func TestSaveFillsCoversMissingFromEnvFile(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	envPath := filepath.Join(dir, "custom.env")
	if err := os.WriteFile(envPath, []byte("QBITTORRENT_URL=http://localhost:8085\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YORKIE_COVER_PROTOCOL", "none")
	cfg, err := LoadEnv(envPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Path = filepath.Join(dir, "yorkie", "config.toml")
	if err := Save(cfg); err != nil {
		t.Fatalf("Save refused an empty file-side cover protocol: %v", err)
	}
	data, err := os.ReadFile(cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `covers = "none"`) {
		t.Fatal("Save wrote the environment's cover protocol into config.toml")
	}
	if cfg.CoverProtocol != CoverNone {
		t.Fatal("Save changed the live cover protocol")
	}
	again, err := Load(cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if again.CoverProtocol != CoverNone {
		t.Errorf("CoverProtocol with the environment = %q, want none", again.CoverProtocol)
	}
	if err := os.Unsetenv("YORKIE_COVER_PROTOCOL"); err != nil {
		t.Fatal(err)
	}
	again, err = Load(cfg.Path)
	if err != nil {
		t.Fatal(err)
	}
	if again.CoverProtocol != CoverAuto {
		t.Errorf("CoverProtocol from the file = %q, want auto", again.CoverProtocol)
	}
}
