package config

import "testing"

// Normalised returns an independent copy with the defaults Save fills in.
func TestNormalisedFillsDefaults(t *testing.T) {
	cfg := &Config{Indexers: []Indexer{{Name: "geek", Categories: []int{2000}}}}
	got := Normalised(cfg)
	if got == cfg {
		t.Fatal("Normalised returned its argument")
	}
	if got.QBittorrentCategory != "AUDIOBOOK" || got.SABnzbdCategory != "audio" || got.CoverProtocol != CoverAuto {
		t.Fatalf("defaults not filled: %+v", got)
	}
	if got.Indexers[0].Label != "geek" {
		t.Fatalf("indexer label not filled: %+v", got.Indexers[0])
	}
	got.Indexers[0].Categories[0] = 9999
	got.QBittorrentCategory = "changed"
	if cfg.Indexers[0].Categories[0] != 2000 || cfg.QBittorrentCategory != "" {
		t.Fatal("Normalised shares state with its argument")
	}
	if Normalised(nil) != nil {
		t.Fatal("Normalised(nil) must stay nil")
	}
}
