package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfiguration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	for _, key := range keys {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load("")
	if err != nil || cfg.QBittorrentCategory != "AUDIOBOOK" || cfg.SABnzbdCategory != "audio" || cfg.CoverProtocol != CoverAuto {
		t.Fatal("missing defaults or configuration failed")
	}
	if cfg.DatabasePath != filepath.Join(dir, "yorkie", "yorkie.db") || cfg.CoverCache != filepath.Join(dir, "yorkie", "covers") {
		t.Fatal("incorrect XDG paths")
	}

	path := filepath.Join(dir, ".env")
	original := "SOURCES:\nAudioBookBay:\nURL=https://bay.invalid\n\nabook.link:\nURL=https://forum.invalid/book\nuser=book\npass=forum#literal\n\nSERVERS:\nAudiobookshelf:\nURL=https://shelf.invalid\nAPI=shelf-secret\nuser=legacy-shelf-user\npass=legacy-shelf-password\n\nSABnzbd:\nURL=https://news.invalid\nAPI=api-secret\nuser=proxy\npass=proxy#$literal\ncategory=audio-test\n\nqBittorrent:\nURL=https://qbit.invalid\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	backup := path + ".pre-yorkie.bak"
	if err := os.WriteFile(backup, []byte("different"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := MigrateFile(path); err == nil {
		t.Fatal("migration accepted a conflicting backup")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != original {
		t.Fatal("migration changed original despite a conflicting backup")
	}
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := MigrateFile(path); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(backup); err != nil || string(got) != original {
		t.Fatal("backup did not preserve the input")
	}
	for _, file := range []string{path, backup} {
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("configuration and backup must be owner-only")
		}
	}
	if got, err := os.ReadFile(path); err != nil || strings.Contains(string(got), "legacy-shelf-") {
		t.Fatal("unexpected Audiobookshelf configuration")
	}
	t.Setenv("QBITTORRENT_CATEGORY", "BOOKS")
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AudiobookshelfURL != "https://shelf.invalid" || cfg.AudiobookshelfAPIKey != "shelf-secret" {
		t.Fatal("migration did not preserve Audiobookshelf API configuration")
	}
	if cfg.AbookPassword != "forum#literal" || cfg.SABnzbdPassword != "proxy#$literal" || cfg.SABnzbdAPIKey != "api-secret" {
		t.Fatal("credential values changed")
	}
	if cfg.QBittorrentURL != "https://qbit.invalid" || cfg.QBittorrentUsername != "" || cfg.QBittorrentCategory != "BOOKS" || cfg.SABnzbdCategory != "audio-test" {
		t.Fatal("invalid category/URL migration or override")
	}
	for _, secret := range []string{"forum#literal", "proxy#$literal", "api-secret", "qbit.invalid", "shelf-secret", "shelf.invalid"} {
		if strings.Contains(cfg.Redacted(), secret) {
			t.Fatal("configuration output exposed a sensitive value")
		}
	}
	t.Setenv("QBITTORRENT_URL", "https://user:endpoint-secret@qbit.invalid/?token=endpoint-secret")
	if _, err := Load(path); err == nil || strings.Contains(err.Error(), "endpoint-secret") {
		t.Fatal("invalid endpoint accepted or exposed")
	}
	t.Setenv("QBITTORRENT_URL", "https://qbit.invalid")
	t.Setenv("QBITTORRENT_PATH_ROOT", "/downloader")
	if _, err := Load(path); err == nil {
		t.Fatal("path translation accepted a missing Audiobookshelf root")
	}
	t.Setenv("AUDIOBOOKSHELF_PATH_ROOT", "/library")
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YORKIE_COVER_PROTOCOL", "bad")
	if _, err := Load(path); err == nil {
		t.Fatal("invalid cover protocol accepted")
	}
}

func TestIndexerConfiguration(t *testing.T) {
	cfg, err := decode(map[string]string{
		"ALTHUB_URL": "https://api.althub.co.za", "ALTHUB_API_KEY": "k1",
		"NZBGEEK_URL": "https://api.nzbgeek.info", "NZBGEEK_API_KEY": "k2",
		"DOGNZB_URL": "https://api.dognzb.cr", "DOGNZB_API_KEY": "k3",
	})
	if err != nil || cfg.AltHUBURL != "https://api.althub.co.za" || cfg.AltHUBAPIKey != "k1" || cfg.NZBgeekURL != "https://api.nzbgeek.info" || cfg.NZBgeekAPIKey != "k2" ||
		cfg.DOGnzbURL != "https://api.dognzb.cr" || cfg.DOGnzbAPIKey != "k3" {
		t.Fatalf("indexers = %+v, %v", cfg, err)
	}
	if strings.Contains(cfg.Redacted(), "k1") || !strings.Contains(cfg.Redacted(), "altHUB configured=true") || !strings.Contains(cfg.Redacted(), "NZBgeek configured=true") || !strings.Contains(cfg.Redacted(), "DOGnzb configured=true") {
		t.Fatalf("redacted: %q", cfg.Redacted())
	}
	for _, bad := range []map[string]string{
		{"ALTHUB_URL": "https://api.althub.co.za"},
		{"NZBGEEK_API_KEY": "k2"},
		{"DOGNZB_URL": "https://api.dognzb.cr"},
		{"NZBGEEK_URL": "https://api.nzbgeek.info/api?apikey=k2", "NZBGEEK_API_KEY": "k2"},
	} {
		if _, err := decode(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
