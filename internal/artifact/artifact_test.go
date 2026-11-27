package artifact

import (
	"crypto/sha1"
	"fmt"
	"strings"
	"testing"
)

func TestTorrentVersionError(t *testing.T) {
	data := []byte("d4:infod6:lengthi1e12:meta versioni2e4:name8:book.mp312:piece lengthi4e6:pieces20:01234567890123456789ee")
	if _, err := ValidateTorrent(data, TorrentLimit); err == nil || err.Error() != "Yorkie supports BitTorrent v1 torrents only" {
		t.Fatalf("unsupported torrent version returned %v", err)
	}
}

func TestArtifactValidation(t *testing.T) {
	info := "d6:lengthi1e4:name8:book.mp312:piece lengthi4e6:pieces20:01234567890123456789e"
	torrent := "d4:info" + info + "e"
	hash, err := ValidateTorrent([]byte(torrent), TorrentLimit)
	if want := fmt.Sprintf("%x", sha1.Sum([]byte(info))); err != nil || hash != want {
		t.Fatalf("hash %q, want %q: %v", hash, want, err)
	}
	for _, data := range []string{"<html>login</html>", "de", torrent + "e", strings.Replace(torrent, "8:book.mp3", "3:../", 1), strings.Repeat("l", 500) + strings.Repeat("e", 500)} {
		if _, err := ValidateTorrent([]byte(data), TorrentLimit); err == nil {
			t.Fatal("malformed torrent accepted")
		}
	}
	if _, err := ValidateTorrent([]byte(torrent), int64(len(torrent)-1)); err == nil {
		t.Fatal("oversized torrent accepted")
	}

	nzb := `<?xml version="1.0"?><!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd"><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file subject="Sample"><segments><segment bytes="5" number="1">sample@example.invalid</segment></segments></file></nzb>`
	if err := ValidateNZB([]byte(nzb), NZBLimit); err != nil {
		t.Fatal(err)
	}
	httpsNZB := strings.Replace(nzb, `xmlns="http://`, `xmlns="https://`, 1)
	if err := ValidateNZB([]byte(httpsNZB), NZBLimit); err != nil {
		t.Fatalf("HTTPS NZB namespace rejected: %v", err)
	}
	for _, data := range []string{`<html/>`, `<nzb/>`, `<nzb><file/></nzb>`, `<nzb><file><segments><segment number="1" bytes="5">&xyz;</segment></segments></file></nzb>`, `<!DOCTYPE nzb [<!ENTITY x SYSTEM "file:///example">]><nzb/>`, nzb + `<other/>`} {
		if err := ValidateNZB([]byte(data), NZBLimit); err == nil {
			t.Fatal("malformed NZB accepted")
		}
	}
	latin := strings.Replace(nzb, `<?xml version="1.0"?>`, `<?xml version="1.0" encoding="iso-8859-1" ?>`, 1)
	latin = strings.Replace(latin, "Sample", "Caf\xe9", 1)
	if err := ValidateNZB([]byte(latin), NZBLimit); err != nil {
		t.Fatalf("Latin-1 NZB rejected: %v", err)
	}
	if err := ValidateNZB([]byte(nzb), int64(len(nzb)-1)); err == nil {
		t.Fatal("oversized NZB accepted")
	}
}
