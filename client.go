package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// Unlike the doklog connection (strictly read-only), the terminal socket is
// read-write: client frames are keystrokes into the server-side pty, resized
// with JSON control envelopes, and the server closes the socket when the
// shell exits.

// dial upgrades req's ws endpoint (BaseURL+Path with params in the query) to a
// websocket, sending the pasted curl's Cookie, Origin and User-Agent headers.
// SkipTLS relaxes certificate verification for wss targets. When the server
// rejects the handshake, the error carries its status and body.
func dial(ctx context.Context, req *Request, params url.Values) (*websocket.Conn, error) {
	target := req.BaseURL + req.Path + "?" + params.Encode()
	if v, ok := strings.CutPrefix(target, "https://"); ok {
		target = "wss://" + v
	} else if v, ok := strings.CutPrefix(target, "http://"); ok {
		target = "ws://" + v
	}

	header := http.Header{}
	var cookieParts []string
	for k, v := range req.Cookies {
		cookieParts = append(cookieParts, k+"="+v)
	}
	if len(cookieParts) > 0 {
		header.Set("Cookie", strings.Join(cookieParts, "; "))
	}
	if req.Origin != "" {
		header.Set("Origin", req.Origin)
	}
	if req.UserAgent != "" {
		header.Set("User-Agent", req.UserAgent)
	}

	// gorilla fills ServerName in; SkipTLS only flips verification off.
	dialer := &websocket.Dialer{
		TLSClientConfig:  &tls.Config{InsecureSkipVerify: req.SkipTLS},
		HandshakeTimeout: 10 * time.Second,
		ReadBufferSize:   32 * 1024,
		WriteBufferSize:  32 * 1024,
	}

	conn, resp, err := dialer.DialContext(ctx, target, header)
	if err != nil {
		if resp != nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
			return nil, fmt.Errorf("dial: HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
		}
		return nil, fmt.Errorf("dial: %w", err)
	}
	return conn, nil
}

// truncate shortens s to at most n runes, appending an ellipsis when cut.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
