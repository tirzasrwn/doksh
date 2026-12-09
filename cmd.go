package main

import (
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

// exitWindow is a rolling-capacity byte count long enough to hold one full
// close banner ("Container closed with code: " + digits) even when the pty
// splits it across frames.
const exitWindow = 256

// runCommand dials, sends cmd, pumps everything back to dst while watching a
// bounded rolling window for the close banner, and returns the parsed exit
// status. Only the window is scanned per frame, so streaming a huge file
// costs no extra CPU or memory. A session that ends without the banner is an
// error rather than a silent success; a banner code above 255 is an error
// too, because os.Exit keeps only the low 8 bits and would turn 256 into 0.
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

	tail := make([]byte, 0, exitWindow)
	end := func() (int, error) {
		code := parseExitCode(string(tail))
		if code < 0 {
			return 0, fmt.Errorf("session ended without a close banner")
		}
		if code > 255 {
			return 0, fmt.Errorf("exit status %d out of range", code)
		}
		return code, nil
	}
	for {
		_, data, rErr := conn.ReadMessage()
		if rErr != nil {
			if isSessionEnd(rErr) {
				return end()
			}
			return 0, fmt.Errorf("read command output: %w", rErr)
		}
		if _, err := dst.Write(data); err != nil {
			return 0, fmt.Errorf("write command output: %w", err)
		}
		tail = append(tail, data...)
		if len(tail) > exitWindow {
			copy(tail, tail[len(tail)-exitWindow:])
			tail = tail[:exitWindow]
		}
		if code := parseExitCode(string(tail)); code >= 0 {
			if code > 255 {
				return 0, fmt.Errorf("exit status %d out of range", code)
			}
			return code, nil
		}
	}
}
