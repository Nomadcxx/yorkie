package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestServiceRequestsStayBounded(t *testing.T) {
	var leaked, replayed atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer other.Close()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/proxy/login":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "cookie-secret", Path: "/proxy"})
			fmt.Fprint(w, "ok")
		case "/proxy/read":
			cookie, err := r.Cookie("session")
			if err != nil || cookie.Value != "cookie-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, "12345")
		case "/proxy/mutate":
			http.Redirect(w, r, "/proxy/replayed", http.StatusTemporaryRedirect)
		case "/proxy/redirect":
			http.Redirect(w, r, "/proxy/read", http.StatusFound)
		case "/proxy/replayed":
			replayed.Add(1)
		case "/proxy/external":
			http.Redirect(w, r, other.URL+"?token=redirect-secret", http.StatusFound)
		case "/proxy/loop":
			http.Redirect(w, r, "/proxy/loop", http.StatusFound)
		default:
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, "body-secret")
		}
	}))
	defer service.Close()
	client, err := New(service.URL+"/proxy", service.Client())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	request := func(ctx context.Context, method, path string) *http.Request {
		t.Helper()
		req, err := client.Request(ctx, method, path, nil)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	if _, err := client.Send(request(ctx, http.MethodPost, "login"), 16); err != nil {
		t.Fatal(err)
	}
	if body, err := client.Read(request(ctx, http.MethodGet, "read"), 5); err != nil || string(body) != "12345" {
		t.Fatalf("bounded read with session failed: %v", err)
	}
	if body, err := client.Read(request(ctx, http.MethodGet, "redirect"), 5); err != nil || string(body) != "12345" {
		t.Fatalf("same-origin read redirect failed: %v", err)
	}
	isolated, err := New(service.URL+"/proxy", service.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := isolated.Read(request(ctx, http.MethodGet, "read"), 5); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("independent clients shared cookies")
	}
	if _, err := client.Read(request(ctx, http.MethodGet, "read"), 4); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("body limit error = %v", err)
	}
	if _, err := client.Send(request(ctx, http.MethodGet, "mutate"), 16); !errors.Is(err, ErrRedirect) || replayed.Load() != 0 {
		t.Fatalf("GET mutation was redirected: %v", err)
	}
	for _, path := range []string{"external", "loop"} {
		if _, err := client.Read(request(ctx, http.MethodGet, path), 16); !errors.Is(err, ErrRedirect) || strings.Contains(err.Error(), "redirect-secret") {
			t.Fatal("unsafe redirect or diagnostic")
		}
	}
	if leaked.Load() != 0 {
		t.Fatal("request escaped service origin")
	}
	if _, err := client.Read(request(ctx, http.MethodGet, "blocked?token=query-secret"), 16); !errors.Is(err, ErrBlocked) ||
		strings.Contains(err.Error(), "query-secret") || strings.Contains(err.Error(), "body-secret") {
		t.Fatal("blocked response was misclassified or exposed")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := client.Read(request(cancelled, http.MethodGet, "read"), 16); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}

// A paced client spaces its requests, and a cancelled wait gives up.
func TestPacedRequestsAreSpaced(t *testing.T) {
	var served atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
	}))
	defer server.Close()
	client, err := New(server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	const gap = 60 * time.Millisecond
	client.Pace(gap)
	start := time.Now()
	for range 3 {
		req, err := client.Request(context.Background(), http.MethodGet, "page", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Read(req, 16); err != nil {
			t.Fatal(err)
		}
	}
	// Starts are spaced on the client; arrival times would add network jitter.
	if took := time.Since(start); took < 2*gap {
		t.Fatalf("three requests took %v, want at least %v", took, 2*gap)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req, err := client.Request(ctx, http.MethodGet, "page", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Read(req, 16); !errors.Is(err, context.Canceled) || served.Load() != 3 {
		t.Fatalf("cancelled wait = %v (requests %d)", err, served.Load())
	}
}

func TestCallReturnsErrorStatusWithBody(t *testing.T) {
	const payload = `{"error":{"code":"unlock_limit"}}`
	var gotTE []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTE = append([]string(nil), r.TransferEncoding...)
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, payload)
	}))
	defer server.Close()
	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	req, err := client.Request(context.Background(), http.MethodGet, "books", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Call(req, 1024)
	if err != nil {
		t.Fatalf("Call error = %v", err)
	}
	if resp.Status != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "7" || string(resp.Body) != payload {
		t.Fatalf("Call = %d %q %q", resp.Status, resp.Header.Get("Retry-After"), string(resp.Body))
	}
	if len(gotTE) != 0 {
		t.Fatalf("GET Call sent Transfer-Encoding %v", gotTE)
	}
}

func TestCallRefusesRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer server.Close()
	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	req, err := client.Request(context.Background(), http.MethodGet, "books", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Call(req, 1024); !errors.Is(err, ErrRedirect) {
		t.Fatalf("Call redirect error = %v, want ErrRedirect", err)
	}
}

func TestCallEnforcesTheByteLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "12345")
	}))
	defer server.Close()
	client, err := New(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	req, err := client.Request(context.Background(), http.MethodGet, "books", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Call(req, 4); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("Call byte limit error = %v, want ErrResponseTooLarge", err)
	}
}
