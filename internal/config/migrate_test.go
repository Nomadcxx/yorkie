package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// envFixture is a prefixed .env carrying fake values for every service the
// format knows, all three indexer presets and the literal-value rules.
const envFixture = "ABOOKLINK_URL=https://abook.link/book/\n" +
	"AUDIOBOOKBAY_URL=https://audiobookbay.lu/\n" +
	"AUDIOBOOKBAY_USERNAME=reader\n" +
	"AUDIOBOOKBAY_PASSWORD=forum#literal\n" +
	"ALTHUB_URL=https://api.althub.co.za\n" +
	"ALTHUB_API_KEY=althub-secret\n" +
	"NZBGEEK_URL=https://api.nzbgeek.info\n" +
	"NZBGEEK_API_KEY=geek-secret\n" +
	"DOGNZB_URL=https://api.dognzb.cr\n" +
	"DOGNZB_API_KEY=dognzb-secret\n" +
	"QBITTORRENT_URL=http://localhost:8085\n" +
	"QBITTORRENT_CATEGORY=BOOKS\n" +
	"SABNZBD_URL=http://localhost:9999\n" +
	"SABNZBD_API_KEY=saber-secret\n" +
	"AUDIOBOOKSHELF_URL=http://127.0.0.1:13378\n" +
	"AUDIOBOOKSHELF_API_KEY=shelf-secret\n" +
	"YORKIE_COVER_PROTOCOL=kitty\n"

// migratedSources lists the renamed .env copies in dir.
func migratedSources(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var kept []os.DirEntry
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".env.migrated-") {
			kept = append(kept, e)
		}
	}
	return kept
}

func TestMigrateKeepsSourceNames(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte(envFixture), 0600); err != nil {
		t.Fatal(err)
	}
	fromEnv, err := LoadEnv(envPath)
	if err != nil {
		t.Fatal(err)
	}
	want := []Indexer{
		{Name: "althub", Label: "altHUB", URL: "https://api.althub.co.za", APIKey: "althub-secret", Categories: []int{3030}, Colour: "185"},
		{Name: "nzbgeek", Label: "NZBgeek", URL: "https://api.nzbgeek.info", APIKey: "geek-secret", Categories: []int{3030}, Colour: "211"},
		{Name: "dognzb", Label: "DOGnzb", URL: "https://api.dognzb.cr", APIKey: "dognzb-secret", Categories: []int{3030}, Colour: "149"},
	}
	if !reflect.DeepEqual(fromEnv.Indexers, want) {
		t.Errorf("indexers = %+v, want the preset trio", fromEnv.Indexers)
	}
	if fromEnv.AbookURL != "https://abook.link/book/" || fromEnv.BayUsername != "reader" || fromEnv.BayPassword != "forum#literal" ||
		fromEnv.QBittorrentURL != "http://localhost:8085" || fromEnv.QBittorrentCategory != "BOOKS" ||
		fromEnv.SABnzbdAPIKey != "saber-secret" || fromEnv.AudiobookshelfAPIKey != "shelf-secret" || fromEnv.CoverProtocol != CoverKitty {
		t.Error("values changed on the way in")
	}

	target := filepath.Join(dir, "config.toml")
	cfg, err := MigrateDefault(target)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Exists || cfg.Path != target {
		t.Error("Migrate did not return the configuration as loaded from config.toml")
	}
	written, err := Load(target)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(target); err != nil || (unixModes && info.Mode().Perm() != 0600) {
		t.Errorf("config.toml mode %v, err %v; want 600", info.Mode().Perm(), err)
	}
	fromEnv.Path = target
	if !reflect.DeepEqual(written, fromEnv) {
		t.Error("the written config.toml does not load equal to the .env")
	}

	if _, err := os.Stat(envPath); !errors.Is(err, os.ErrNotExist) {
		t.Error("Migrate left the .env under its old name")
	}
	kept := migratedSources(t, dir)
	if len(kept) != 1 || len(kept[0].Name()) != len(".env.migrated-")+14 || !strings.HasPrefix(kept[0].Name(), ".env.migrated-20") {
		t.Fatalf("renamed sources = %v, want one .env.migrated-<14 digits>", kept)
	}
	if info, err := kept[0].Info(); err != nil || (unixModes && info.Mode().Perm() != 0600) {
		t.Errorf("renamed source mode %v, err %v; want 600", info.Mode().Perm(), err)
	}
}

func TestMigrateIgnoresEnvironment(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	envPath := filepath.Join(dir, ".env")
	body := "SABNZBD_URL=http://localhost:9999\nSABNZBD_API_KEY=file-secret\nQBITTORRENT_URL=http://localhost:8085\n"
	if err := os.WriteFile(envPath, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SABNZBD_API_KEY", "exported-other")
	t.Setenv("QBITTORRENT_URL", "")

	// The explicit --env-file load still lets the environment override.
	fromEnv, err := LoadEnv(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if fromEnv.SABnzbdAPIKey != "exported-other" || fromEnv.QBittorrentURL != "" {
		t.Error("LoadEnv no longer applies the environment overrides")
	}

	cfg, err := Migrate(envPath, filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "config.toml")
	if !cfg.Exists || cfg.Path != target {
		t.Error("Migrate did not return the configuration as loaded from config.toml")
	}
	written, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(written), "exported-other") {
		t.Error("config.toml holds a value from the environment")
	}
	// What the file loads as, once the environment stops overriding it.
	clearEnv(t)
	stored, err := Load(target)
	if err != nil {
		t.Fatal(err)
	}
	if stored.SABnzbdAPIKey != "file-secret" || stored.QBittorrentURL != "http://localhost:8085" {
		t.Error("config.toml did not keep the file's values")
	}
}

func TestMigrateRefusesExistingConfig(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("QBITTORRENT_URL=http://localhost:8085\n"), 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "config.toml")
	original := []byte("# my own comments\n")
	if err := os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(envPath, target); err == nil {
		t.Fatal("Migrate overwrote an existing config.toml")
	} else if !strings.Contains(err.Error(), "config.toml already exists") || !strings.Contains(err.Error(), target) {
		t.Errorf("refusal does not name the path and the problem: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, original) {
		t.Error("the refused migration changed config.toml")
	}
	if _, err := os.Stat(envPath); err != nil {
		t.Error("the refused migration consumed the .env")
	}
	if len(migratedSources(t, dir)) != 0 {
		t.Error("the refused migration renamed the .env anyway")
	}
}

func TestDefaultEnvIsMigratedOnce(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	confDir := filepath.Join(dir, "yorkie")
	if err := os.Mkdir(confDir, 0700); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(confDir, ".env")
	body := "QBITTORRENT_URL=http://localhost:8085\nALTHUB_URL=https://api.althub.co.za\nALTHUB_API_KEY=althub-secret\n"
	if err := os.WriteFile(envPath, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(confDir, "config.toml")
	if !cfg.Exists || cfg.Path != target {
		t.Error("Load did not return the migrated config.toml")
	}
	if cfg.QBittorrentURL != "http://localhost:8085" || len(cfg.Indexers) != 1 || cfg.Indexers[0].Name != "althub" {
		t.Error("the automatic migration lost values")
	}
	if _, err := os.Stat(envPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the .env survived the migration")
	}
	kept := migratedSources(t, confDir)
	if len(kept) != 1 {
		t.Fatalf("renamed sources = %v, want exactly one", kept)
	}
	if info, err := kept[0].Info(); err != nil || (unixModes && info.Mode().Perm() != 0600) {
		t.Errorf("renamed source mode %v, err %v; want 600", info.Mode().Perm(), err)
	}

	again, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, cfg) {
		t.Error("the second Load returned a different configuration")
	}
	if len(migratedSources(t, confDir)) != 1 {
		t.Error("the second Load migrated again")
	}
}

func TestMigrateLeavesExplicitSourceAlone(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	target, err := DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(filepath.Dir(target), ".env")
	if err := os.WriteFile(envPath, []byte(envFixture), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(envPath, 0644); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(envPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := Migrate(envPath, target)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Exists || cfg.Path != target {
		t.Error("Migrate did not return the configuration as loaded from config.toml")
	}
	after, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("the explicitly passed .env disappeared: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("Migrate changed the bytes of an explicitly passed file")
	}
	info, err := os.Stat(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if unixModes && info.Mode().Perm() != 0644 {
		t.Errorf("explicit file mode = %v, want it left at 644", info.Mode().Perm())
	}
	if !info.ModTime().Equal(stamp) {
		t.Error("Migrate touched the modification time of an explicitly passed file")
	}
	if len(migratedSources(t, filepath.Dir(target))) != 0 {
		t.Error("Migrate renamed an explicitly passed file")
	}
}

func TestEnvFileFlagIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	envPath := filepath.Join(dir, "old.env")
	if err := os.WriteFile(envPath, []byte(legacyEnvFixture), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(envPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadEnv(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(envPath); err != nil || !bytes.Equal(before, after) {
		t.Error("LoadEnv changed the file")
	}
	info, err := os.Stat(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(stamp) {
		t.Error("LoadEnv touched the modification time")
	}
	if len(migratedSources(t, dir)) != 0 {
		t.Error("LoadEnv renamed the file")
	}
	if _, err := os.Stat(filepath.Join(dir, "yorkie", "config.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Error("LoadEnv wrote a config.toml")
	}
	if cfg.Path != envPath || !cfg.Exists {
		t.Error("the configuration does not record its source file")
	}
	if cfg.QBittorrentURL != "https://qbit.invalid" || cfg.SABnzbdCategory != "audio-test" {
		t.Error("the legacy values were not read")
	}
}

func TestLoadEnvErrorNamesKeyNotValue(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	tests := []struct {
		name, body string
		wants      []string
		secret     string
	}{
		{"unknown key", "QBITTORRENT_URL=http://localhost:8085\nSABNZBD_KEY=s3cret-value\n", []string{"SABNZBD_KEY", "line 2"}, "s3cret-value"},
		{"not an assignment", "hunter2s3cret\n", nil, "hunter2s3cret"},
	}
	for _, tt := range tests {
		path := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(path, []byte(tt.body), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadEnv(path)
		if err == nil {
			t.Errorf("%s: accepted", tt.name)
			continue
		}
		for _, want := range append(tt.wants, path, "line") {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error lacks %q: %v", tt.name, want, err)
			}
		}
		if strings.Contains(err.Error(), tt.secret) {
			t.Errorf("%s: error exposed a value: %v", tt.name, err)
		}
	}
}

func TestMigrateIgnoresAbookLogin(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	envPath := filepath.Join(dir, ".env")
	body := "ABOOKLINK_URL=https://abook.link/book/\nABOOKLINK_USERNAME=olduser\nABOOKLINK_PASSWORD=old-legacy-secret\n"
	if err := os.WriteFile(envPath, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "config.toml")
	cfg, err := Migrate(envPath, target)
	if err != nil {
		t.Fatalf("Migrate legacy abook.link .env: %v", err)
	}
	if cfg.AbookURL != "https://abook.link/book/" || cfg.AbookEnabled() {
		t.Fatalf("url=%q enabled=%t", cfg.AbookURL, cfg.AbookEnabled())
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "olduser") || strings.Contains(text, "old-legacy-secret") {
		t.Fatalf("migrated config.toml kept legacy login:\n%s", text)
	}
}
