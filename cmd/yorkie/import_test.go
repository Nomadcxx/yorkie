package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeArr answers the indexer and download-client endpoints of a *arr
// service, recording the key header each request carries.
func fakeArr(t *testing.T, hits *map[string]int, key *string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(*hits)[r.URL.Path]++
		*key = r.Header.Get("X-Api-Key")
		switch r.URL.Path {
		case "/api/v3/indexer":
			fmt.Fprint(w, `[{"name":"NZBgeek","enable":true,"protocol":"usenet","implementation":"Newznab",`+
				`"fields":[{"name":"baseUrl","value":"https://api.nzbgeek.info"},{"name":"apiPath","value":"/api"},`+
				`{"name":"apiKey","value":"feedkey"}]}]`)
		case "/api/v1/indexer":
			fmt.Fprint(w, `[{"id":3,"name":"NZBgeek","enable":true,"protocol":"usenet","implementation":"Newznab",`+
				`"capabilities":{"categories":[{"id":3030}]}}]`)
		case "/api/v3/downloadclient":
			fmt.Fprint(w, `[{"name":"QB","implementation":"QBittorrent","fields":[`+
				`{"name":"host","value":"192.168.1.5"},{"name":"port","value":8080},`+
				`{"name":"username","value":"admin"},{"name":"password","value":"pw"}]},`+
				`{"name":"SAB","implementation":"Sabnzbd","fields":[`+
				`{"name":"host","value":"sab"},{"name":"port","value":8080},`+
				`{"name":"apiKey","value":"sabkey"}]},{"name":"uTorrent","implementation":"UTorrent"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Sonarr and Radarr answer with both lists, Prowlarr with indexers only and
// without touching the client endpoint, and a bad setup fails before any
// request is made.
func TestImportServices(t *testing.T) {
	hits := map[string]int{}
	var gotKey string
	srv := fakeArr(t, &hits, &gotKey)

	indexers, clients, err := importServices(context.Background(), "sonarr", srv.URL, "serkret")
	if err != nil {
		t.Fatal(err)
	}
	if len(indexers) != 1 || indexers[0].Name != "NZBgeek" || indexers[0].URL != "https://api.nzbgeek.info" ||
		indexers[0].APIKey != "feedkey" || len(indexers[0].Categories) != 1 || indexers[0].Categories[0] != 3030 {
		t.Fatalf("indexers = %+v", indexers)
	}
	if len(clients) != 2 || clients[0].Kind != "qbittorrent" || clients[0].URL != "http://192.168.1.5:8080" ||
		clients[1].Kind != "sabnzbd" || clients[1].URL != "http://sab:8080" || clients[1].APIKey != "sabkey" {
		t.Fatalf("clients = %+v", clients)
	}
	if gotKey != "serkret" {
		t.Fatal("the seam lost the request key")
	}

	hits, gotKey = map[string]int{}, ""
	indexers, clients, err = importServices(context.Background(), "prowlarr", srv.URL, "pk")
	if err != nil {
		t.Fatal(err)
	}
	if len(indexers) != 1 || indexers[0].APIKey != "pk" {
		t.Fatalf("prowlarr indexers = %+v", indexers)
	}
	if clients != nil {
		t.Fatalf("prowlarr clients = %+v, want none", clients)
	}
	if hits["/api/v1/indexer"] != 1 || hits["/api/v3/downloadclient"] != 0 {
		t.Fatalf("endpoint hits = %+v", hits)
	}

	if _, _, err := importServices(context.Background(), "sonarr", srv.URL, ""); err == nil {
		t.Fatal("an empty key fetched anyway")
	}
	if _, _, err := importServices(context.Background(), "notarr", srv.URL, "k"); err == nil {
		t.Fatal("an unknown kind fetched anyway")
	}
}
