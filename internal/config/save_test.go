package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// testConfig is a Default aimed at dir with the derived paths filled in, so a
// round trip through Load can be compared field by field.
func testConfig(dir string) *Config {
	c := Default()
	c.Path = filepath.Join(dir, "yorkie", "config.toml")
	c.DatabasePath = filepath.Join(dir, "yorkie", "yorkie.db")
	c.CoverCache = filepath.Join(dir, "yorkie", "covers")
	return c
}

// testEnv points every XDG variable at dir and clears the overrides.
func testEnv(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	clearEnv(t)
}

// unixModes reports whether file modes mean anything here: Windows keeps only
// a read-only bit.
var unixModes = runtime.GOOS != "windows"

func TestSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)

	c := testConfig(dir)
	c.AbookURL = "https://abook.link/book/"
	c.AbookAPIKey = "abook_fixture_key"
	c.BayURL = "https://audiobookbay.lu/"
	c.BayUsername = "reader"
	c.BayPassword = `p"a\ss#$'ü  `
	c.QBittorrentURL = "http://localhost:8085"
	c.SABnzbdURL = "http://localhost:9999"
	c.SABnzbdAPIKey = "saber-secret"
	c.Indexers = []Indexer{
		{Name: "althub", Label: "altHUB", URL: "https://api.althub.co.za", APIKey: "indexer-secret", Categories: []int{3030}, Colour: "185"},
		{Name: "my-new", Label: "My New", URL: "https://api.other.invalid", APIKey: "other-secret", Categories: []int{3030, 7000}, Colour: "0080"},
	}
	c.Theme.List = [2]Colour{"#00ff88", "66"}
	c.Theme.Accent = "#d7af5f"
	c.Theme.Sources["my-new"] = "#00ff88"
	c.Keys.Quit = "x"

	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	if unixModes && info.Mode().Perm() != 0600 {
		t.Fatalf("file mode %v; want 600", info.Mode().Perm())
	}
	info, err = os.Stat(filepath.Dir(c.Path))
	if err != nil {
		t.Fatal(err)
	}
	if unixModes && info.Mode().Perm() != 0700 {
		t.Fatalf("directory mode %v; want 700", info.Mode().Perm())
	}
	data, err := os.ReadFile(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# Yorkie configuration. Edit here or in Yorkie (F5 Settings, or `yorkie setup`).",
		"# Yorkie rewrites this file when you save from the app; your own comments are not kept.",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("file lacks header %q", want)
		}
	}
	if n := strings.Count(string(data), "[[indexers]]"); n != len(c.Indexers) {
		t.Errorf("file holds %d indexer blocks, want %d", n, len(c.Indexers))
	}

	got, err := Load(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	got.Exists = false
	if !reflect.DeepEqual(got, c) {
		t.Error("loaded config differs from the saved one")
	}
}

func TestSaveAllowsAbookLinkWithoutAPIKey(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	c := testConfig(dir)
	if err := os.MkdirAll(filepath.Dir(c.Path), 0700); err != nil {
		t.Fatal(err)
	}
	old := []byte("[sources.abooklink]\nurl = \"https://abook.link\"\n")
	if err := os.WriteFile(c.Path, old, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(c.Path)
	if err != nil {
		t.Fatalf("older config needs to open for repair: %v", err)
	}
	if err := Save(c); err != nil {
		t.Fatalf("saving abook.link URL without api_key failed: %v", err)
	}
	if c.AbookEnabled() {
		t.Fatal("abook.link without api_key reported enabled")
	}
}

func TestSaveKeepsBackup(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)

	c := testConfig(dir)
	c.QBittorrentURL = "http://localhost:8085"
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.Path + ".bak"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the first save wrote a backup")
	}

	c.QBittorrentURL = "http://localhost:18085"
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	bak := c.Path + ".bak"
	info, err := os.Stat(bak)
	if err != nil {
		t.Fatal(err)
	}
	if unixModes && info.Mode().Perm() != 0600 {
		t.Fatalf("backup mode %v; want 600", info.Mode().Perm())
	}
	previous, err := os.ReadFile(bak)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(previous, first) {
		t.Error("backup does not match the first file")
	}
}

func TestFailedSaveChangesNothing(t *testing.T) {
	if !unixModes {
		t.Skip("Windows does not enforce a read-only directory mode")
	}
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	dir := t.TempDir()
	testEnv(t, dir)

	c := testConfig(dir)
	c.QBittorrentURL = "http://localhost:8085"
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(c.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(c.Path), 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(filepath.Dir(c.Path), 0700); err != nil {
			t.Fatal(err)
		}
	})

	c.QBittorrentURL = "http://localhost:18085"
	if err := Save(c); err == nil {
		t.Fatal("saved into a read-only directory")
	}
	got, err := os.ReadFile(c.Path)
	if err != nil || !bytes.Equal(got, original) {
		t.Error("the failed save changed the file")
	}
	entries, err := os.ReadDir(filepath.Dir(c.Path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("the failed save left %s behind", e.Name())
		}
	}
}

func TestSaveRefusesInvalid(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)

	c := testConfig(dir)
	c.BayUsername = "reader"
	c.BayPassword = "nope-secret"
	c.Keys.Search = "j"

	err := Save(c)
	if err == nil {
		t.Fatal("an invalid config was written")
	}
	if !strings.Contains(err.Error(), c.Path) || !strings.Contains(err.Error(), "keys.search") {
		t.Errorf("error names neither the path nor the key: %v", err)
	}
	if strings.Contains(err.Error(), "nope-secret") {
		t.Error("error exposed a secret")
	}
	if _, err := os.Stat(c.Path); !errors.Is(err, os.ErrNotExist) {
		t.Error("the refused save wrote the file")
	}
	if _, err := os.Stat(filepath.Dir(c.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the refused save created the directory")
	}
}

// Yorkie renders TOML, so it must never overwrite a file that is not one.
// A config discovered through --env-file is a shell environment: writing
// rendered TOML over it would destroy the variables it holds.
func TestSaveRefusesNonTOML(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)

	env := filepath.Join(dir, ".env")
	before := "SABNZBD_API_KEY=env-secret\nQBITTORRENT_URL=http://localhost:8085\n"
	if err := os.WriteFile(env, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}

	c := testConfig(dir)
	c.Path = env
	err := Save(c)
	if err == nil {
		t.Fatal("Save overwrote a .env file")
	}
	if !strings.Contains(err.Error(), env) || !strings.Contains(err.Error(), ".toml") {
		t.Errorf("error = %v, want it to name the path and TOML", err)
	}
	if strings.Contains(err.Error(), "env-secret") {
		t.Error("the refusal exposed a value from the file")
	}
	after, err := os.ReadFile(env)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Errorf("the .env changed:\n%s", after)
	}

	c = testConfig(dir)
	c.Path = filepath.Join(dir, "settings")
	if err := Save(c); err == nil {
		t.Error("Save wrote to a path with no extension")
	}
}

func TestSaveDropsLegacyAbookLogin(t *testing.T) {
	dir := t.TempDir()
	testEnv(t, dir)
	path := filepath.Join(dir, "yorkie", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	body := "[sources.abooklink]\nurl = \"https://abook.link/book/\"\nusername = \"u\"\npassword = \"legacy-secret\"\napi_key = \"abook_TESTKEY\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `api_key = "abook_TESTKEY"`) {
		t.Fatalf("saved config missing api_key:\n%s", text)
	}
	if strings.Contains(text, "legacy-secret") || strings.Contains(text, `username = "u"`) {
		t.Fatalf("saved config kept legacy abook.link credentials:\n%s", text)
	}
}
