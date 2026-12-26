package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Nomadcxx/yorkie/internal/config"
)

func TestProbeEasyNews(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pass, _ := r.BasicAuth(); pass != "right" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()
	old := easyNewsURL
	easyNewsURL = server.URL
	defer func() { easyNewsURL = old }()

	cfg := config.Default()
	if err := probe(context.Background(), cfg, "easynews"); err == nil || err.Error() != "EasyNews is not configured" {
		t.Errorf("unset: %v", err)
	}
	cfg.EasyNewsUsername, cfg.EasyNewsPassword = "easy-user", "wrong"
	if err := probe(context.Background(), cfg, "easynews"); err == nil || !strings.Contains(err.Error(), "service rejected authorization") {
		t.Errorf("bad login: %v", err)
	}
	cfg.EasyNewsPassword = "right"
	if err := probe(context.Background(), cfg, "easynews"); err != nil {
		t.Errorf("good login: %v", err)
	}
}

func TestProbeNZBKing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/signin.html":
			w.Write([]byte(`<form action="/signin/"><input name="csrfmiddlewaretoken" value="t"></form>`))
		case r.PostFormValue("current-password") == "right":
			w.Write([]byte(`{"status":0}`))
		default:
			w.Write([]byte(`{"status":2}`))
		}
	}))
	defer server.Close()
	old := nzbKingURL
	nzbKingURL = server.URL
	defer func() { nzbKingURL = old }()

	cfg := config.Default()
	if err := probe(context.Background(), cfg, "nzbking"); err == nil || err.Error() != "NZBKing is not configured" {
		t.Errorf("unset: %v", err)
	}
	cfg.NZBKingUsername, cfg.NZBKingPassword = "king-user", "wrong"
	if err := probe(context.Background(), cfg, "nzbking"); err == nil || !strings.Contains(err.Error(), "service rejected authorization") {
		t.Errorf("bad login: %v", err)
	}
	cfg.NZBKingPassword = "right"
	if err := probe(context.Background(), cfg, "nzbking"); err != nil {
		t.Errorf("good login: %v", err)
	}
}
