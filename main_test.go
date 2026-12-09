package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A minimal but valid Dokploy terminal ws curl for fixtures that need one line.
const dokployTerminalCurlMin = `curl --url 'wss://dokploy.example.internal/docker-container-terminal?containerId=ffffffffffff&activeWay=sh&serviceId=fakeServiceId' -H 'Origin: https://dokploy.example.internal' -b 'better-auth.session_token=REDACTED.redacted%3D'`

func TestResolveInputArg(t *testing.T) {
	dir := t.TempDir()
	if err := writeService(dir, "ui", dokployTerminalCurlMin+"\n"); err != nil {
		t.Fatal(err)
	}
	if got, _, err := resolveInputArg("curl 'wss://h/stored'", dir); err != nil || got != "curl 'wss://h/stored'" {
		t.Errorf("inline = %q, %v", got, err)
	}
	upper := " CURL 'wss://h/inline-upper'"
	if got, _, err := resolveInputArg(upper, dir); err != nil || got != strings.TrimSpace(upper) {
		t.Errorf("upper = %q, %v", got, err)
	}
	if got, _, err := resolveInputArg("ui", dir); err != nil || got != dokployTerminalCurlMin+"\n" {
		t.Errorf("stored = %q, %v", got, err)
	}
	if _, _, err := resolveInputArg("missing", dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing err = %v, want os.ErrNotExist", err)
	}
}

func TestPrintServices(t *testing.T) {
	dir := t.TempDir()
	if err := writeService(dir, "worker", "curl 'wss://h/2'\n"); err != nil {
		t.Fatal(err)
	}
	if err := writeService(dir, "api", "curl 'wss://h/1'\n"); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := printServices(&buf, dir); err != nil {
		t.Fatalf("printServices: %v", err)
	}
	if buf.String() != "api\nworker\n" {
		t.Errorf("output = %q, want %q", buf.String(), "api\nworker\n")
	}
	buf.Reset()
	if err := printServices(&buf, t.TempDir()); err != nil || buf.Len() != 0 {
		t.Errorf("empty store = %q, %v, want empty and nil", buf.String(), err)
	}
}

func TestReorderArgs(t *testing.T) {
	const curlArg = `curl --url "wss://h/docker-container-terminal?containerId=abc" -H "Origin: https://h" -b "better-auth.session_token=k"`
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"service after curl", []string{curlArg, "--service", "api"}, []string{"--service", "api", curlArg}},
		{"service flag before service unchanged", []string{"--service", "api"}, []string{"--service", "api"}},
		{"curl token is never split", []string{curlArg, "--list"}, []string{"--list", curlArg}},
		{"service after curl single token", []string{"curl 'wss://h' --service x", "--service", "api"}, []string{"--service", "api", "curl 'wss://h' --service x"}},
		{"equals form after service", []string{"api", "--service=api2"}, []string{"--service=api2", "api"}},
		{"cmd after service", []string{"api", "--cmd", "ls -la"}, []string{"--cmd", "ls -la", "api"}},
		{"allow-write after curl", []string{curlArg, "-allow-write", "--cmd", "touch /tmp/x"}, []string{"-allow-write", "--cmd", "touch /tmp/x", curlArg}},
		{"list untouched", []string{"--list"}, []string{"--list"}},
		{"unknown flag not reordered", []string{"api", "--bogus"}, []string{"api", "--bogus"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reorderArgs(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("reorderArgs(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseInputAddsSource(t *testing.T) {
	_, err := parseInput("not a curl", "curls/api.curl")
	if err == nil || !strings.Contains(err.Error(), "curls/api.curl") {
		t.Errorf("err = %v, want it to name the file", err)
	}
	if _, err := parseInput(dokployTerminalCurl, "curls/api.curl"); err != nil {
		t.Errorf("valid curl failed: %v", err)
	}
}

func TestResolveInputArgReturnsSource(t *testing.T) {
	dir := t.TempDir()
	if err := writeService(dir, "api", dokployTerminalCurl+"\n"); err != nil {
		t.Fatal(err)
	}
	if _, src, err := resolveInputArg("api", dir); err != nil || src != filepath.Join(dir, "api.curl") {
		t.Errorf("source = %q, %v", src, err)
	}
	if _, src, err := resolveInputArg(dokployTerminalCurl, dir); err != nil || src != "" {
		t.Errorf("inline source = %q, %v", src, err)
	}
}
