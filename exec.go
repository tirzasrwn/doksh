package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/term"
)

// buildResizeMessage renders the JSON envelope the Dokploy server's
// parseResizeMessage expects (apps/dokploy/server/wss/utils.ts): a non-tty
// size returns "" so callers send nothing. Regular keystrokes never start
// with "{", so JSON distinguishes control frames from pty input.
func buildResizeMessage(cols, rows int) string {
	if cols <= 0 || rows <= 0 || cols > 1000 || rows > 1000 {
		return ""
	}
	return `{"type":"resize","cols":` + strconv.Itoa(cols) + `,"rows":` + strconv.Itoa(rows) + `}`
}

// setTerminalSize overwrites the cols/rows URL params with the local TTY
// size, clamped to the server's own 1..1000 range (parseTerminalSize), so the
// initial size and any later resize agree; everything else, including
// serviceId, is preserved.
func setTerminalSize(params url.Values, cols, rows int) {
	cols = clampSize(cols)
	rows = clampSize(rows)
	params.Set("cols", strconv.Itoa(cols))
	params.Set("rows", strconv.Itoa(rows))
}

func clampSize(n int) int {
	if n < 1 {
		return 1
	}
	if n > 1000 {
		return 1000
	}
	return n
}

// attach dials the terminal WebSocket and mirrors the local TTY into the
// server-side pty: keystrokes out, pty output to stdout, SIGWINCH resizes.
// The server closes the socket when the shell exits, which ends the session
// as success; any other transport error is returned.
func attach(ctx context.Context, req *Request, params url.Values) error {
	terminalInput := os.Stdin
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		var err error
		terminalInput, err = os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			return fmt.Errorf("open controlling terminal: %w", err)
		}
		defer terminalInput.Close()
	}
	fd := int(terminalInput.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return fmt.Errorf("enable raw terminal: %w", err)
	}
	defer term.Restore(fd, oldState)

	if cols, rows, sizeErr := term.GetSize(fd); sizeErr == nil && cols > 0 && rows > 0 {
		setTerminalSize(params, cols, rows)
	}

	conn, err := dial(ctx, req, params)
	if err != nil {
		return err
	}
	defer conn.Close()

	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	resizes := make(chan os.Signal, 1)
	signal.Notify(resizes, syscall.SIGWINCH)
	defer signal.Stop(resizes)

	errs := make(chan error, 2)
	done := make(chan struct{})
	ww := &wsWriter{conn: conn}
	go websocketToWriter(conn, os.Stdout, errs)
	go readerToWebsocket(ww, bufio.NewReader(terminalInput), errs)
	go resizeLoop(ww, fd, resizes, done)

	select {
	case sig := <-interrupts:
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, sig.String()), time.Now().Add(time.Second))
		close(done)
		return nil
	case err := <-errs:
		close(done)
		if isSessionEnd(err) {
			return nil
		}
		return err
	}
}

// wsWriter serializes non-control writes on one websocket connection.
// gorilla allows a single concurrent writer: overlapping WriteMessage calls
// panic with "concurrent write to websocket connection". doksh has two
// writer goroutines (keystrokes and SIGWINCH resize frames), so both send
// through wsWriter. WriteControl is concurrency-safe and stays outside.
type wsWriter struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (w *wsWriter) writeFrame(kind int, data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.conn.WriteMessage(kind, data)
}

// resizeLoop reacts to every SIGWINCH by sending the terminal size as a JSON
// control frame. Write errors are ignored there on purpose: they race the
// shell exit, and the main select will surface its own end of the connection
// anyway.
func resizeLoop(ww *wsWriter, fd int, resizes <-chan os.Signal, done <-chan struct{}) {
	for {
		select {
		case <-resizes:
			cols, rows, err := term.GetSize(fd)
			if err != nil || cols < 1 || rows < 1 {
				continue
			}
			msg := buildResizeMessage(clampSize(cols), clampSize(rows))
			if msg == "" {
				continue
			}
			if wErr := ww.writeFrame(websocket.TextMessage, []byte(msg)); wErr != nil {
				return
			}
		case <-done:
			return
		}
	}
}

// isSessionEnd treats a normal shell exit as success. Dokploy closes the
// WebSocket when the exec session ends, which the client reports as close
// 1006 (CloseAbnormalClosure) or a bare EOF.
func isSessionEnd(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseAbnormalClosure)
}

func websocketToWriter(conn *websocket.Conn, dst io.Writer, errs chan<- error) {
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			errs <- err
			return
		}
		if kind != websocket.BinaryMessage && kind != websocket.TextMessage {
			continue
		}
		if _, err := dst.Write(data); err != nil {
			errs <- fmt.Errorf("write terminal output: %w", err)
			return
		}
	}
}

func readerToWebsocket(ww *wsWriter, src io.Reader, errs chan<- error) {
	buffer := make([]byte, 32*1024)
	for {
		n, err := src.Read(buffer)
		if n > 0 {
			if writeErr := ww.writeFrame(websocket.BinaryMessage, buffer[:n]); writeErr != nil {
				errs <- fmt.Errorf("write WebSocket: %w", writeErr)
				return
			}
		}
		if err != nil {
			errs <- err
			return
		}
	}
}
