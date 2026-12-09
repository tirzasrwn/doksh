package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"

	"github.com/gorilla/websocket"
)

// --cmd mode runs a command in the existing shell pty and exits with its
// status. There is no clean stdout/stderr separation on a pty, so the output
// is passed through raw (echo, prompt, ANSI escapes included) — ponytail:
// upgrade to a marker protocol if script output must be parseable.
//
// Exit status: the client sends `cmd` followed by `exit`, and the Dokploy
// server prints "Container closed with code: N" when the shell session ends;
// that N is the docker exec exit status (the shell's own status), so parsing
// it avoids any marker handshake.

var closeCodeRE = regexp.MustCompile(`Container closed with code: (\d+)`)

// parseExitCode returns the last close banner's code, or -1 when absent.
func parseExitCode(out string) int {
	locs := closeCodeRE.FindAllStringSubmatchIndex(out, -1)
	if len(locs) == 0 {
		return -1
	}
	last := locs[len(locs)-1]
	n, err := strconv.Atoi(out[last[2]:last[3]])
	if err != nil {
		return -1
	}
	return n
}

// sendCommand types the command and the exit sentinel into the pty.
func sendCommand(ww *wsWriter, cmd string) error {
	return ww.writeFrame(websocket.BinaryMessage, []byte(cmd+"\nexit\n"))
}

// runCommand dials, sends cmd, pumps everything back to dst while buffering
// it, and returns the parsed exit status. A session that ends without the
// close banner is an error rather than a silent success.
func runCommand(ctx context.Context, req *Request, params url.Values, cmd string, dst io.Writer) (int, error) {
	conn, err := dial(ctx, req, params)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	ww := &wsWriter{conn: conn}
	if err := sendCommand(ww, cmd); err != nil {
		return 0, fmt.Errorf("send command: %w", err)
	}

	var buf bytes.Buffer
	out := io.MultiWriter(dst, &buf)
	for {
		_, data, rErr := conn.ReadMessage()
		if rErr != nil {
			if isSessionEnd(rErr) {
				if code := parseExitCode(buf.String()); code >= 0 {
					return code, nil
				}
				return 0, fmt.Errorf("session ended without a close banner")
			}
			return 0, fmt.Errorf("read command output: %w", rErr)
		}
		if _, err := out.Write(data); err != nil {
			return 0, fmt.Errorf("write command output: %w", err)
		}
		if code := parseExitCode(buf.String()); code >= 0 {
			return code, nil
		}
	}
}
