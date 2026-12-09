package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Gorilla allows one concurrent non-control writer per connection (v1.5.3:
// overlapping writes trigger panic("concurrent write to websocket connection")).
// doksh writes from two goroutines: keystrokes (readerToWebsocket) and SIGWINCH
// resize frames (resizeLoop). Both must go through the serialized wsWriter.
// This test drives exactly those two production paths concurrently; run the
// suite with -race.
func TestConcurrentResizeAndKeystrokeWrites(t *testing.T) {
	srv, _ := fakeWS(t, func(c *websocket.Conn, r *http.Request) {
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
	req := testReq(srv.URL)
	conn, err := dial(context.Background(), req, req.Params)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	ww := &wsWriter{conn: conn}
	errs := make(chan error, 2)
	done := make(chan struct{})
	defer close(done)

	// Keystroke path: 4096-byte chunks from an infinite-ish reader.
	input := strings.NewReader(strings.Repeat("x", 1<<20))
	go readerToWebsocket(ww, input, errs)

	// Resize path: the same frames resizeLoop sends on SIGWINCH.
	go func() {
		for i := 0; i < 500; i++ {
			msg := buildResizeMessage(80+i%5, 24)
			if msg == "" {
				continue
			}
			if wErr := ww.writeFrame(websocket.TextMessage, []byte(msg)); wErr != nil {
				errs <- wErr
				return
			}
		}
	}()

	select {
	case err := <-errs:
		if err != nil && !isSessionEnd(err) {
			t.Fatalf("concurrent writes failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out: writers deadlocked")
	}
}
