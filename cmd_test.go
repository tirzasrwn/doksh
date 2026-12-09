package main

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestParseExitCode(t *testing.T) {
	if got := parseExitCode("foo\nContainer closed with code: 3\n"); got != 3 {
		t.Errorf("parseExitCode(code 3) = %d, want 3", got)
	}
	// The last close message wins: retries echo it more than once.
	if got := parseExitCode("Container closed with code: 0\nContainer closed with code: 7\n"); got != 7 {
		t.Errorf("parseExitCode(two lines) = %d, want 7 (last wins)", got)
	}
	if got := parseExitCode("session ended silently\n"); got != -1 {
		t.Errorf("parseExitCode(no message) = %d, want -1", got)
	}
}

func TestRunCommandExitCodePassesOutputThrough(t *testing.T) {
	var gotInput []string
	srv, _ := fakeWS(t, func(c *websocket.Conn, r *http.Request) {
		for {
			_, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			gotInput = append(gotInput, string(msg))
			c.WriteMessage(websocket.TextMessage, []byte("total 0\n"))
			c.WriteMessage(websocket.TextMessage, []byte("\nContainer closed with code: 3\n"))
		}
	})
	req := testReq(srv.URL)
	var out bytes.Buffer
	code, err := runCommand(context.Background(), req, req.Params, "ls -la /app", &out)
	if err != nil {
		t.Fatalf("runCommand: %v", err)
	}
	if code != 3 {
		t.Errorf("exit code = %d, want 3 (from the server close message)", code)
	}
	if !bytes.Contains(out.Bytes(), []byte("total 0")) {
		t.Errorf("output not passed through: %q", out.String())
	}
	// The injected input must be exactly the command and the exit sentinel.
	if len(gotInput) == 0 || gotInput[0] != "ls -la /app\nexit\n" {
		t.Errorf("sent command = %q, want %q", gotInput, "ls -la /app\nexit\n")
	}
}

func TestRunCommandCleanExit(t *testing.T) {
	srv, _ := fakeWS(t, func(c *websocket.Conn, r *http.Request) {
		c.WriteMessage(websocket.TextMessage, []byte("\nContainer closed with code: 0\n"))
		// Give the client time to read before the server tears the socket down.
		time.Sleep(50 * time.Millisecond)
	})
	req := testReq(srv.URL)
	var out bytes.Buffer
	code, err := runCommand(context.Background(), req, req.Params, "true", &out)
	if err != nil {
		t.Fatalf("runCommand: %v", err)
	}
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
}

func TestRunCommandNoExitCodeIsError(t *testing.T) {
	srv, _ := fakeWS(t, func(c *websocket.Conn, r *http.Request) {
		c.WriteMessage(websocket.TextMessage, []byte("output with no close banner\n"))
		time.Sleep(50 * time.Millisecond)
	})
	req := testReq(srv.URL)
	var out bytes.Buffer
	if _, err := runCommand(context.Background(), req, req.Params, "ls", &out); err == nil {
		t.Fatal("a session that ends without a close banner must be an error, not exit 0")
	}
}

// os.Exit keeps only the low 8 bits, so a fake or echoed banner with a code
// above 255 must not masquerade as a success (256 & 0xff == 0).
func TestRunCommandExitCodeOutOfRangeIsError(t *testing.T) {
	srv, _ := fakeWS(t, func(c *websocket.Conn, r *http.Request) {
		c.WriteMessage(websocket.TextMessage, []byte(" Container closed with code: 256\n"))
		time.Sleep(50 * time.Millisecond)
	})
	req := testReq(srv.URL)
	var out bytes.Buffer
	_, err := runCommand(context.Background(), req, req.Params, "ls", &out)
	if err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("runCommand err = %v, want an out-of-range error", err)
	}
}
