package main

import "testing"

// Faithful copy of a real dokploy terminal curl captured from Chrome DevTools
// (the /docker-container-terminal WebSocket handshake), with the domain and
// cookie values replaced by dummies. Every odd header the browser adds is
// present on purpose: doksh must ignore them and still find the cookie,
// Origin, and User-Agent.
const dokployTerminalCurl = `curl --url 'wss://dokploy.example.internal/docker-container-terminal?containerId=50d8c3fe0226&activeWay=sh&cols=93&rows=17&serviceId=esbzlWyKenKXeT08Snkpq' \
  -H 'Upgrade: websocket' \
  -H 'Sec-GPC: 1' \
  -H 'Origin: https://dokploy.example.internal' \
  -H 'Cache-Control: no-cache' \
  -H 'Accept-Language: en-US,en;q=0.9' \
  -H 'Pragma: no-cache' \
  -b '__stripe_mid=DUMMYSTRIPETOKEN00; better-auth.session_token=DUMMYSESSIONTOKEN.abcdefghijkl%2B0WbXk1BgcROF4KCuI1VuWXWUhs%3D; __stripe_sid=DUMMYSTRIPESID0' \
  -H 'Connection: Upgrade' \
  -H 'Sec-WebSocket-Key: GXMbsIV61CHCWxvJWW7BxA==' \
  -H 'User-Agent: Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36' \
  -H 'Sec-WebSocket-Version: 13' \
  -H 'Sec-WebSocket-Extensions: permessage-deflate; client_max_window_bits'`

func TestParseCurlRealTerminalCurl(t *testing.T) {
	req, err := parseCurl(dokployTerminalCurl)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	if req.BaseURL != "wss://dokploy.example.internal" {
		t.Errorf("BaseURL = %q", req.BaseURL)
	}
	if req.Path != "/docker-container-terminal" {
		t.Errorf("Path = %q", req.Path)
	}
	want := map[string]string{
		"containerId": "50d8c3fe0226",
		"activeWay":   "sh",
		"cols":        "93",
		"rows":        "17",
		"serviceId":   "esbzlWyKenKXeT08Snkpq",
	}
	for k, v := range want {
		if got := req.Params.Get(k); got != v {
			t.Errorf("param %s = %q, want %q", k, got, v)
		}
	}
	if got := req.Cookies["better-auth.session_token"]; got != "DUMMYSESSIONTOKEN.abcdefghijkl%2B0WbXk1BgcROF4KCuI1VuWXWUhs%3D" {
		t.Errorf("session cookie not kept verbatim: %q", got)
	}
	if req.Origin != "https://dokploy.example.internal" {
		t.Errorf("Origin = %q", req.Origin)
	}
	if req.UserAgent == "" {
		t.Error("UserAgent not captured from -H")
	}
	if err := prepareTerminalRequest(req); err != nil {
		t.Errorf("prepareTerminalRequest: %v", err)
	}
}

func TestParseCurlTerminalDefaults(t *testing.T) {
	in := `curl 'wss://dokploy.example.internal/docker-container-terminal?containerId=50d8c3fe0226' -b 'better-auth.session_token=abc.def'`
	req, err := parseCurl(in)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	if err := prepareTerminalRequest(req); err != nil {
		t.Fatalf("prepareTerminalRequest: %v", err)
	}
	if req.Params.Get("activeWay") != "" || req.Params.Get("cols") != "" || req.Params.Get("rows") != "" {
		t.Errorf("prepareTerminalRequest added defaults: %v", req.Params)
	}
}

func TestPrepareTerminalRejectsLogsPath(t *testing.T) {
	in := `curl 'wss://h.example.internal/docker-container-logs?containerId=50d8c3fe0226&tail=100' -b 'better-auth.session_token=k'`
	req, err := parseCurl(in)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	err = prepareTerminalRequest(req)
	if err == nil {
		t.Fatal("expected logs curl rejected")
	}
	if got := err.Error(); got != "URL is not a Dokploy container terminal endpoint (/docker-container-terminal)" {
		t.Errorf("error = %q", got)
	}
}

func TestPrepareTerminalValidatesShell(t *testing.T) {
	for _, shell := range []string{"bash", "/bin/zsh", "ash", ""} {
		req, err := parseCurl(`curl 'wss://h/docker-container-terminal?containerId=50d8c3fe0226&activeWay=` + shell + `' -b 'better-auth.session_token=k'`)
		if err != nil {
			t.Fatalf("parseCurl: %v", err)
		}
		if err := prepareTerminalRequest(req); err != nil {
			t.Errorf("activeWay=%q rejected: %v", shell, err)
		}
	}
	for _, shell := range []string{"python", "sh;rm", "sh%20-rf"} {
		req, err := parseCurl(`curl 'wss://h/docker-container-terminal?containerId=50d8c3fe0226&activeWay=` + shell + `' -b 'better-auth.session_token=k'`)
		if err == nil {
			err = prepareTerminalRequest(req)
		}
		if err == nil {
			t.Errorf("activeWay=%q accepted", shell)
		}
	}
}

func TestPrepareTerminalRequiresContainerId(t *testing.T) {
	noID := `curl 'wss://h/docker-container-terminal?activeWay=sh' -b 'better-auth.session_token=k'`
	req, err := parseCurl(noID)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	if err := prepareTerminalRequest(req); err == nil {
		t.Error("expected containerId missing rejected")
	}
	req2, err := parseCurl(`curl 'wss://h/docker-container-terminal?containerId=my-app.1' -b 'better-auth.session_token=k'`)
	if err != nil {
		t.Fatalf("parseCurl: %v", err)
	}
	if err := prepareTerminalRequest(req2); err != nil {
		t.Errorf("container name id rejected: %v", err)
	}
}
