package main

import (
	"errors"
	"io"
	"net/url"
	"testing"

	"github.com/gorilla/websocket"
)

func TestBuildResizeMessage(t *testing.T) {
	if got, want := buildResizeMessage(93, 17), `{"type":"resize","cols":93,"rows":17}`; got != want {
		t.Errorf("buildResizeMessage(93,17) = %q, want %q", got, want)
	}
	if got := buildResizeMessage(-1, 0); got != "" {
		t.Errorf("buildResizeMessage(-1,0) = %q, want empty", got)
	}
}

func TestSetTerminalSize(t *testing.T) {
	params := url.Values{"containerId": {"50d8c3fe0226"}, "cols": {"93"}, "rows": {"17"}}
	setTerminalSize(params, 120, 40)
	if got, want := params.Get("cols"), "120"; got != want {
		t.Errorf("cols = %q, want %q", got, want)
	}
	if got, want := params.Get("rows"), "40"; got != want {
		t.Errorf("rows = %q, want %q", got, want)
	}
	if got, want := params.Get("containerId"), "50d8c3fe0226"; got != want {
		t.Errorf("containerId must survive: %q", got)
	}
}

func TestIsSessionEnd(t *testing.T) {
	for _, err := range []error{
		io.EOF,
		io.ErrUnexpectedEOF,
		&websocket.CloseError{Code: websocket.CloseNormalClosure},
		&websocket.CloseError{Code: websocket.CloseGoingAway},
		&websocket.CloseError{Code: websocket.CloseAbnormalClosure},
	} {
		if !isSessionEnd(err) {
			t.Errorf("isSessionEnd(%v) = false, want true", err)
		}
	}
	if isSessionEnd(errors.New("boom")) {
		t.Error("plain error is not a session end")
	}
	if isSessionEnd(&websocket.CloseError{Code: 4003}) {
		t.Error("close 4003 (not authorized) is not a session end")
	}
}
