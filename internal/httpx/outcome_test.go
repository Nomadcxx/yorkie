package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func send(t *testing.T, endpoint string) error {
	t.Helper()
	c, err := New(endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	req, err := c.Request(context.Background(), http.MethodPost, "x", strings.NewReader("body"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Send(req, 1024)
	return err
}

func TestSendReportsNeverSent(t *testing.T) {
	s := httptest.NewServer(nil)
	s.Close()
	if err := send(t, s.URL); !errors.Is(err, ErrNotSent) || !Definite(err) {
		t.Fatalf("closed server = %v", err)
	}
}

func TestLostReplyIsNotDefinite(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	defer s.Close()
	if err := send(t, s.URL); err == nil || Definite(err) {
		t.Fatalf("lost reply = %v", err)
	}
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer broken.Close()
	if err := send(t, broken.URL); err == nil || Definite(err) {
		t.Fatalf("500 = %v", err)
	}
}

func TestClientErrorsAreDefinite(t *testing.T) {
	for _, code := range []int{400, 401, 403, 404, 413, 429} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		err := send(t, s.URL)
		s.Close()
		if !Definite(err) {
			t.Errorf("%d = %v, want definite", code, err)
		}
		if code == 400 && !strings.Contains(err.Error(), "400") {
			t.Errorf("400 text = %q", err)
		}
	}
}

func TestSetTimeoutAllowsSlowBody(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		time.Sleep(200 * time.Millisecond)
		w.Write([]byte("done"))
	}))
	defer s.Close()
	for limit, ok := range map[time.Duration]bool{50 * time.Millisecond: false, 5 * time.Second: true} {
		c, err := New(s.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		c.SetTimeout(limit)
		req, _ := c.Request(context.Background(), http.MethodGet, "", nil)
		body, err := c.Read(req, 1024)
		if ok && (err != nil || string(body) != "done") || !ok && !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("limit %v: %q, %v", limit, body, err)
		}
	}
}
