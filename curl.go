package main

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

type Request struct {
	BaseURL   string
	Path      string
	Cookies   map[string]string
	Origin    string
	UserAgent string
	SkipTLS   bool
	Params    url.Values
}

func parseCurl(input string) (*Request, error) {
	args, err := tokenize(input)
	if err != nil {
		return nil, fmt.Errorf("tokenize: %w", err)
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("empty curl input")
	}
	if strings.ToLower(args[0]) != "curl" {
		return nil, fmt.Errorf("input must start with `curl`")
	}
	args = args[1:]

	req := &Request{
		Cookies: map[string]string{},
		Params:  url.Values{},
	}

	var rawURL string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-k" || a == "--insecure":
			req.SkipTLS = true
		case a == "-b" || a == "--cookie" || a == "--cookie-jar":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%s requires a value", a)
			}
			i++
			parseCookies(args[i], req.Cookies)
		case strings.HasPrefix(a, "--cookie=") || strings.HasPrefix(a, "--cookie-jar="):
			parseCookies(strings.SplitN(a, "=", 2)[1], req.Cookies)
		case strings.HasPrefix(a, "-b") && len(a) > 2 && !strings.HasPrefix(a, "--"):
			parseCookies(a[2:], req.Cookies)
		case a == "-H" || a == "--header":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%s requires a value", a)
			}
			i++
			parseHeader(args[i], req)
		case strings.HasPrefix(a, "--header="):
			parseHeader(strings.SplitN(a, "=", 2)[1], req)
		case strings.HasPrefix(a, "-H") && len(a) > 2 && !strings.HasPrefix(a, "--"):
			parseHeader(a[2:], req)
		case a == "--url":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("%s requires a value", a)
			}
			i++
			if rawURL == "" {
				rawURL = args[i]
			}
		case strings.HasPrefix(a, "--url="):
			if rawURL == "" {
				rawURL = strings.SplitN(a, "=", 2)[1]
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			i = skipFlagValue(args, i)
		default:
			if rawURL == "" {
				rawURL = a
			}
		}
	}

	if rawURL == "" {
		return nil, fmt.Errorf("no URL found in curl")
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		// Do not echo rawURL: it can carry query-string credentials.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return nil, fmt.Errorf("parse URL: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("URL missing scheme or host")
	}
	if u.Scheme != "wss" && u.Scheme != "ws" && u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("URL scheme %q is not a Dokploy WebSocket endpoint", u.Scheme)
	}

	scheme := u.Scheme
	if scheme == "https" {
		scheme = "wss"
	}
	if scheme == "http" {
		scheme = "ws"
	}
	req.BaseURL = scheme + "://" + u.Host
	req.Path = u.Path
	// ParseQuery, not u.Query(): a literal `;` in the query (an injection
	// probe like activeWay=sh;rm) is a ParseQuery error in Go, and the
	// Dokploy server (URLSearchParams) rejects the same input, so refusing
	// here matches the server instead of swallowing the error.
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, fmt.Errorf("parse URL query: %w", err)
	}
	for k, vs := range q {
		for _, v := range vs {
			req.Params.Set(k, v)
		}
	}

	if _, ok := req.Cookies["better-auth.session_token"]; !ok {
		return nil, fmt.Errorf("cookie `better-auth.session_token` not found; paste the full `-b` value from DevTools")
	}

	return req, nil
}
func parseHeader(s string, req *Request) {
	name, val, ok := strings.Cut(s, ":")
	if !ok {
		return
	}
	name = strings.TrimSpace(name)
	val = strings.TrimSpace(val)
	switch {
	case strings.EqualFold(name, "Origin"):
		req.Origin = val
	case strings.EqualFold(name, "User-Agent"):
		req.UserAgent = val
	}
}

func parseCookies(s string, dst map[string]string) {
	for _, part := range strings.Split(s, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		dst[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
}

// skipFlagValue returns the index of the last argument belonging to the flag at
// args[i]. Long flags carrying an inline =value and short flags with an attached
// value are self-contained; otherwise a known value flag consumes the next
// non-flag argument.
func skipFlagValue(args []string, i int) int {
	a := args[i]
	if strings.HasPrefix(a, "--") {
		if strings.Contains(a, "=") {
			return i
		}
		if looksLikeFlagWithValue(a) && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			return i + 1
		}
		return i
	}
	if len(a) > 2 {
		return i // value attached, e.g. -m5
	}
	if shortFlagTakesValue(a[1]) && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
		return i + 1
	}
	return i
}

func looksLikeFlagWithValue(flag string) bool {
	if strings.Contains(flag, "=") {
		return false
	}
	switch flag {
	case "-d", "--data", "--data-raw", "--data-binary", "--data-urlencode",
		"-u", "--user", "-A", "--user-agent", "-e", "--referer",
		"-X", "--request", "-o", "--output", "-T", "--upload-file",
		"-m", "--max-time", "--connect-timeout", "--retry", "--retry-delay",
		"--retry-max-time", "--resolve", "--cacert", "--capath", "--cert",
		"--cert-type", "--key", "--key-type", "--proxy", "-x", "--interface",
		"--limit-rate", "--form", "-F", "--form-string", "--max-redirs",
		"--connect-to", "--local-port", "--trace", "--trace-ascii",
		"--unix-socket", "--request-target", "-w", "--write-out",
		"-D", "--dump-header", "-c", "--cookie-jar", "-E":
		return true
	}
	return false
}

func shortFlagTakesValue(c byte) bool {
	switch c {
	case 'd', 'u', 'A', 'e', 'X', 'o', 'T', 'm', 'x', 'F', 'w', 'D', 'c', 'E',
		'r', 'b', 'H', 'K', 'C', 'P', 'Q', 't', 'U', 'y', 'Y', 'z':
		return true
	}
	return false
}

// tokenize splits a curl command into shell-like arguments,
// honoring single quotes, double quotes, and backslash line continuations.
func tokenize(input string) ([]string, error) {
	var out []string
	var cur strings.Builder
	quote := byte(0)

	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}

	for i := 0; i < len(input); i++ {
		c := input[i]
		switch {
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case quote == c:
			quote = 0
		case quote != 0 && c == '\\' && quote == '"' && i+1 < len(input):
			i++
			cur.WriteByte(input[i])
		case quote == 0 && c == '\\':
			if i+1 < len(input) && (input[i+1] == '\n' || input[i+1] == '\r') {
				if input[i+1] == '\r' && i+2 < len(input) && input[i+2] == '\n' {
					i += 2
				} else {
					i++
				}
				continue
			}
			cur.WriteByte(c)
		case quote == 0 && (c == ' ' || c == '\t' || c == '\n' || c == '\r'):
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote", quote)
	}
	flush()
	return out, nil
}

const terminalPath = "/docker-container-terminal"

// allowedShells mirrors the Dokploy server's isValidShell list
// (apps/dokploy/server/wss/utils.ts).
var allowedShells = map[string]bool{
	"sh":        true,
	"bash":      true,
	"zsh":       true,
	"ash":       true,
	"/bin/sh":   true,
	"/bin/bash": true,
	"/bin/zsh":  true,
	"/bin/ash":  true,
}

// Container ids (any docker id length), short ids, and plain names:
// the UI cell and the CLI URL rewrite accept what a person copies from
// `docker ps` or types as a service/container name.
var cidRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,127}$`)

// prepareTerminalRequest validates that the paste points at Dokploy's container
// terminal WebSocket and completes the request. Unlike the logs endpoint the
// server applies its own defaults, so no params are added here; the client
// overwrites cols/rows with the local TTY size before dialing. A missing
// Origin is synthesized from the URL host.
func prepareTerminalRequest(req *Request) error {
	path := strings.TrimSuffix(req.Path, "/")
	if path != terminalPath {
		return fmt.Errorf("URL is not a Dokploy container terminal endpoint (%s)", terminalPath)
	}

	if req.Params.Get("containerId") == "" {
		return fmt.Errorf("containerId missing from URL")
	}
	if id := req.Params.Get("containerId"); !cidRE.MatchString(id) {
		return fmt.Errorf("containerId has an unexpected format")
	}
	if shell := req.Params.Get("activeWay"); shell != "" && !allowedShells[shell] {
		return fmt.Errorf("invalid activeWay (shell) parameter")
	}

	if req.Origin == "" {
		host := req.BaseURL
		for _, p := range []string{"wss://", "https://", "ws://", "http://"} {
			host = strings.TrimPrefix(host, p)
		}
		req.Origin = "https://" + host
	}
	return nil
}
