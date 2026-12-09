package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeWS starts a plain-HTTP test server whose connections are upgraded to
// websockets with gorilla's Upgrader. It returns the server and a counter of
// upgrade attempts.
func fakeWS(t *testing.T, handler func(c *websocket.Conn, r *http.Request)) (*httptest.Server, *int32) {
	t.Helper()
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		up := &websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		handler(c, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &attempts
}

// testReq builds a Request pointing at a test server.
func testReq(base string) *Request {
	return &Request{
		BaseURL:   base,
		Path:      terminalPath,
		Cookies:   map[string]string{"better-auth.session_token": "tok", "other": "v"},
		Origin:    "https://dokploy.example.internal",
		UserAgent: "doksh-test/1",
		Params:    url.Values{"containerId": {"abc123"}, "activeWay": {"sh"}, "cols": {"80"}, "rows": {"24"}},
	}
}

func TestDialSendsHeaders(t *testing.T) {
	headers := make(chan http.Header, 1)
	srv, _ := fakeWS(t, func(c *websocket.Conn, r *http.Request) {
		headers <- r.Header.Clone()
	})
	req := testReq(srv.URL)
	conn, err := dial(context.Background(), req, req.Params)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	select {
	case h := <-headers:
		if got, want := h.Get("Origin"), "https://dokploy.example.internal"; got != want {
			t.Errorf("Origin = %q, want %q", got, want)
		}
		if got, want := h.Get("User-Agent"), "doksh-test/1"; got != want {
			t.Errorf("User-Agent = %q, want %q", got, want)
		}
		cookie := h.Get("Cookie")
		if !strings.Contains(cookie, "better-auth.session_token=tok") || !strings.Contains(cookie, "other=v") {
			t.Errorf("Cookie = %q, want both cookies", cookie)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the server to see the handshake")
	}
}

func TestDialSurfacesServerReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not authorized", http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)

	req := testReq(srv.URL)
	_, err := dial(context.Background(), req, req.Params)
	if err == nil {
		t.Fatal("dial against a rejecting server must fail")
	}
	errText := err.Error()
	if !strings.Contains(errText, "not authorized") || !strings.Contains(errText, "400") {
		t.Errorf("error %q omits the server reason (status or body)", errText)
	}
}

func TestDialTLSSkip(t *testing.T) {
	var attempts int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		up := &websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
	}))
	t.Cleanup(srv.Close)

	// https base URL must map to wss.
	req := testReq(srv.URL)
	req.SkipTLS = true
	conn, err := dial(context.Background(), req, req.Params)
	if err != nil {
		t.Fatalf("dial wss with SkipTLS: %v", err)
	}
	conn.Close()
	if n := atomic.LoadInt32(&attempts); n != 1 {
		t.Fatalf("server attempts = %d, want 1", n)
	}

	// Without SkipTLS the self-signed test cert must be rejected.
	req.SkipTLS = false
	if _, err := dial(context.Background(), req, req.Params); err == nil {
		t.Fatal("dial without SkipTLS must fail on the self-signed cert")
	}
}
