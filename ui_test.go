package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const goodCurl = `curl 'wss://h/docker-container-terminal?containerId=abc&activeWay=sh&cols=93&rows=17&serviceId=svc' -H 'Origin: https://h' -b 'better-auth.session_token=k'`

func newTestServer(t *testing.T) (*uiServer, http.Handler) {
	t.Helper()
	s, err := newUIServer(filepath.Join(t.TempDir(), "curls"))
	if err != nil {
		t.Fatal(err)
	}
	s.token = "testtoken"
	return s, s.handler()
}

func postForm(h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandlerRejectsMissingToken(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestTokenCookieAuthenticates(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=testtoken", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "doksh_ui" {
		t.Fatalf("cookies = %v, want one doksh_ui cookie", cookies)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cookie auth status = %d, want 200", rec.Code)
	}
}

func TestSaveListEditDelete(t *testing.T) {
	s, h := newTestServer(t)
	if rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {goodCurl}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=testtoken", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "api") {
		t.Fatalf("list status = %d", rec.Code)
	}
	if !strings.Contains(body, "better-auth.session_token=k") || !strings.Contains(body, "containerId=abc") {
		t.Fatal("row does not show the editable curl")
	}
	if !strings.Contains(body, `action="/save?t=testtoken"`) {
		t.Error("row has no save action")
	}

	if rec := postForm(h, "/delete?t=testtoken", url.Values{"name": {"api"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete status = %d", rec.Code)
	}
	if names, _ := listServices(s.dir); len(names) != 0 {
		t.Errorf("store not empty after delete: %v", names)
	}
}

func TestSaveRejectsInvalidCurl(t *testing.T) {
	s, h := newTestServer(t)
	rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {"not a curl"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if names, _ := listServices(s.dir); len(names) != 0 {
		t.Errorf("store changed on invalid save: %v", names)
	}
}

func TestSaveRejectsInvalidName(t *testing.T) {
	s, h := newTestServer(t)
	rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"../evil"}, "curl": {goodCurl}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "..", "evil.curl")); err == nil {
		t.Error("wrote outside the store")
	}
}

func TestCrossOriginPostRejected(t *testing.T) {
	_, h := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/save?t=testtoken", strings.NewReader("name=api&curl="+url.QueryEscape(goodCurl)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestCorruptFileRendersEditableRow(t *testing.T) {
	s, h := newTestServer(t)
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "broken.curl"), []byte("<<truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=testtoken", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "broken") {
		t.Fatalf("status = %d, body = %s", rec.Code, body)
	}
	if !strings.Contains(body, "unparseable") {
		t.Error("corrupt row not marked unparseable")
	}
	if !strings.Contains(body, `formaction="/delete?t=testtoken"`) {
		t.Error("corrupt row is not deletable")
	}
	if !strings.Contains(body, "<textarea") || !strings.Contains(body, "&lt;&lt;truncated") {
		t.Error("corrupt row is not editable")
	}
}

func TestDeleteMissingReturns404(t *testing.T) {
	_, h := newTestServer(t)
	rec := postForm(h, "/delete?t=testtoken", url.Values{"name": {"gone"}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestSaveRequiresPost(t *testing.T) {
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/save?t=testtoken", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestPostGitignoreWritesRelativePath(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	nested := filepath.Join(root, "svc", "api")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(cwd) })

	s, err := newUIServer("curls")
	if err != nil {
		t.Fatal(err)
	}
	s.token = "testtoken"
	h := s.handler()
	if rec := postForm(h, "/gitignore?t=testtoken", url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	b, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	if !strings.Contains(string(b), "svc/api/curls/") {
		t.Errorf(".gitignore = %q, want svc/api/curls/", b)
	}
}

func TestNormalizeUIAddr(t *testing.T) {
	ok := map[string]string{
		"":               "127.0.0.1:0",
		"8080":           "127.0.0.1:8080",
		"127.0.0.1:9000": "127.0.0.1:9000",
		"localhost:9000": "localhost:9000",
		"[::1]:9000":     "[::1]:9000",
	}
	for in, want := range ok {
		got, err := normalizeUIAddr(in)
		if err != nil || got != want {
			t.Errorf("normalizeUIAddr(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"0.0.0.0:8080", "192.168.1.5:8080", "example.com:80", "::1:8080", "-1", "127.0.0.1:99999", "[::1]:70000"} {
		if _, err := normalizeUIAddr(in); err == nil {
			t.Errorf("normalizeUIAddr(%q) accepted a bad address", in)
		}
	}
}

func TestParseCurlErrorDoesNotEchoInput(t *testing.T) {
	_, err := parseCurl("better-auth.session_token=SECRETCOOKIEVALUE")
	if err == nil {
		t.Fatal("expected a parse error")
	}
	if strings.Contains(err.Error(), "SECRETCOOKIEVALUE") {
		t.Errorf("parse error leaked input: %v", err)
	}
	if _, err := parseCurl(`curl 'wss://h/?better-auth.session_token=SECRETKEYINURL' -H 'Origin: https://h' -b 'better-auth.session_token=k'`); err != nil {
		if strings.Contains(err.Error(), "SECRETKEYINURL") {
			t.Errorf("parse error leaked URL: %v", err)
		}
	}
}

func TestListShowsCredentialBannerOutsideRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	_, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=testtoken", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(strings.ToLower(body), "credential") {
		t.Error("no credential warning outside a git repo")
	}
	if strings.Contains(body, "/gitignore") {
		t.Error("gitignore button shown outside a git repo")
	}
}

func TestRelTime(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	cases := map[string]string{
		"30s":  "just now",
		"5m":   "5m ago",
		"3h":   "3h ago",
		"48h":  "2d ago",
		"720h": "2026-11-02",
	}
	for delta, want := range cases {
		d, err := time.ParseDuration(delta)
		if err != nil {
			t.Fatal(err)
		}
		if got := relTime(now.Add(-d), now); got != want {
			t.Errorf("relTime(-%s) = %q, want %q", delta, got, want)
		}
	}
}

func TestListSortsByUpdatedDesc(t *testing.T) {
	s, h := newTestServer(t)
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(s.dir, "api.curl")
	newer := filepath.Join(s.dir, "worker.curl")
	for _, p := range []string{old, newer} {
		if err := os.WriteFile(p, []byte(goodCurl), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := os.Chtimes(old, now.Add(-48*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newer, now.Add(-time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=testtoken", nil))
	body := rec.Body.String()
	if i, j := strings.Index(body, "worker"), strings.Index(body, "api"); i < 0 || j < 0 || i > j {
		t.Errorf("newest row not first: worker=%d api=%d", i, j)
	}
}

func TestListShowsStorePath(t *testing.T) {
	s, h := newTestServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=testtoken", nil))
	abs, err := filepath.Abs(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Body.String(), abs) {
		t.Errorf("page does not show the store path %q", abs)
	}
}

// TestListShowsWSParams covers the doksh adaptation: each row shows the ws
// params parsed from the stored curl.
func TestListShowsWSParams(t *testing.T) {
	s, h := newTestServer(t)
	if err := writeService(s.dir, "api", goodCurl); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=testtoken", nil))
	body := rec.Body.String()
	// Asserting on the whole body is only a smoke check: the raw curl is
	// echoed in an editable textarea, so it carries any substring anyway.
	// TestWSParamsPanel pins the panel contents exactly.
	for _, want := range []string{"activeWay=sh", "cols=93", "rows=17", "serviceId=svc"} {
		if !strings.Contains(body, want) {
			t.Errorf("params panel missing %q", want)
		}
	}
}

func TestWSParamsPanel(t *testing.T) {
	p := url.Values{
		"containerId": {"abc"},
		"activeWay":   {"sh"},
		"cols":        {"93"},
		"rows":        {"17"},
		"serviceId":   {"svc"},
		"runType":     {"native"},
		"tail":        {"5"},
	}
	got := wsParams(p)
	want := "activeWay=sh cols=93 rows=17 serviceId=svc"
	if got != want {
		t.Errorf("wsParams = %q, want %q (terminal keys only)", got, want)
	}
}

const fullID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestValidContainerID(t *testing.T) {
	for _, s := range []string{fullID, "ffffffffffff", "abc", "web", "web_1", "web-1", "web.1"} {
		if !validContainerID(s) {
			t.Errorf("validContainerID(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "a", "a b", fullID + "/x", "../" + fullID, "a$"} {
		if validContainerID(s) {
			t.Errorf("validContainerID(%q) = true, want false", s)
		}
	}
}

func TestHostOf(t *testing.T) {
	cases := map[string]string{
		"wss://h":      "https://h",
		"wss://h:9443": "https://h:9443",
		"ws://h":       "http://h",
	}
	for in, want := range cases {
		req, err := parseCurl(`curl '` + in + `/docker-container-terminal?containerId=abc' -b 'better-auth.session_token=k'`)
		if err != nil {
			t.Fatalf("parseCurl(%q): %v", in, err)
		}
		if got := hostOf(req); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRewriteContainer(t *testing.T) {
	in := `curl 'wss://h/docker-container-terminal?containerId=8f3a1c2d9e&tail=5&since=all' -H 'Origin: https://h' -b 'better-auth.session_token=k'`
	got, err := rewriteContainer(in, fullID)
	if err != nil {
		t.Fatalf("rewriteContainer: %v", err)
	}
	want := strings.Replace(in, "containerId=8f3a1c2d9e", "containerId="+fullID, 1)
	if got != want {
		t.Errorf("rewrite = %q, want %q", got, want)
	}
	if _, err := rewriteContainer(`curl 'wss://h/docker-container-terminal?tail=5' -H 'Origin: https://h' -b 'better-auth.session_token=k'`, fullID); err == nil {
		t.Error("URL without containerId should error")
	}
}

func TestSaveRewritesContainerWhenTextareaUntouched(t *testing.T) {
	s, h := newTestServer(t)
	if rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {goodCurl}}); rec.Code != http.StatusSeeOther {
		t.Fatal(rec.Code)
	}
	rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {goodCurl}, "container": {fullID}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got, _ := readService(s.dir, "api")
	if !strings.Contains(got, "containerId="+fullID) {
		t.Errorf("stored curl not rewritten: %s", got)
	}
	if !strings.Contains(got, "better-auth.session_token=k") || !strings.Contains(got, "Origin: https://h") {
		t.Error("rewrite changed the credentials")
	}
}

func TestSavePastedCurlWinsOverStaleContainer(t *testing.T) {
	s, h := newTestServer(t)
	postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {goodCurl}})
	newCurl := strings.Replace(goodCurl, "containerId=abc", "containerId=def", 1)
	rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {newCurl}, "container": {fullID}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	got, _ := readService(s.dir, "api")
	if !strings.Contains(got, "containerId=def") || strings.Contains(got, fullID) {
		t.Errorf("stale container overwrote the pasted curl: %s", got)
	}
}

func TestSaveRejectsBadContainer(t *testing.T) {
	s, h := newTestServer(t)
	postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {goodCurl}})
	for _, bad := range []string{"a", "a b", fullID + "/x", "../" + fullID} {
		rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {goodCurl}, "container": {bad}})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("container %q status = %d, want 400", bad, rec.Code)
		}
	}
	if got, _ := readService(s.dir, "api"); !strings.Contains(got, "containerId=abc") {
		t.Errorf("file changed after a rejected id: %s", got)
	}
}

func TestSaveContainerWithoutContainersPath(t *testing.T) {
	s, h := newTestServer(t)
	noContainer := `curl 'wss://h/docker-container-terminal?tail=5&since=all' -H 'Origin: https://h' -b 'better-auth.session_token=k'`
	postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {noContainer}})
	rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {noContainer}, "container": {fullID}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if got, _ := readService(s.dir, "api"); got != noContainer+"\n" && got != noContainer {
		t.Errorf("file changed on a rejected rewrite: %q", got)
	}
}

func TestListHasContainerField(t *testing.T) {
	s, h := newTestServer(t)
	if err := writeService(s.dir, "api", goodCurl); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?t=testtoken", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `name="container"`) || !strings.Contains(body, `value="abc"`) {
		t.Error("container cell is not an editable field with the current id")
	}
}

func TestSaveKeepsNonHexIDWhenTextareaEdited(t *testing.T) {
	s, h := newTestServer(t)
	if err := writeService(s.dir, "api", goodCurl); err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(goodCurl, "cols=93", "cols=99", 1)
	rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {edited}, "container": {"abc"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got, _ := readService(s.dir, "api")
	if !strings.Contains(got, "cols=99") || !strings.Contains(got, "containerId=abc") {
		t.Errorf("stored curl = %q", got)
	}
}

func TestSavePastedCurlWithSamePrefixWins(t *testing.T) {
	s, h := newTestServer(t)
	stored := `curl 'wss://h/docker-container-terminal?containerId=myapp-blue&tail=5&since=all' -H 'Origin: https://h' -b 'better-auth.session_token=k'`
	if err := writeService(s.dir, "api", stored); err != nil {
		t.Fatal(err)
	}
	fresh := strings.Replace(stored, "myapp-blue", "myapp-green", 1)
	rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {fresh}, "container": {"myapp-blue"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if got, _ := readService(s.dir, "api"); !strings.Contains(got, "myapp-green") {
		t.Errorf("pasted curl lost: %q", got)
	}
}

func TestRewriteTouchesOnlyTheURL(t *testing.T) {
	in := `curl -H 'Referer: https://h/docker-container-terminal?containerId=HEADERID' 'wss://h/docker-container-terminal?containerId=abc&tail=5&since=all' -H 'Origin: https://h' -b 'better-auth.session_token=k'`
	got, err := rewriteContainer(in, fullID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "containerId=HEADERID") {
		t.Errorf("header rewritten: %s", got)
	}
	if !strings.Contains(got, "containerId="+fullID) {
		t.Errorf("url not rewritten: %s", got)
	}
}

func TestContainerSegmentIsLiteralAndFull(t *testing.T) {
	in := `curl 'wss://h/docker-container-terminal?containerId=` + fullID + `-blue&tail=5&since=all' -H 'Origin: https://h' -b 'better-auth.session_token=k'`
	if got := containerSegment(in); got != fullID+"-blue" {
		t.Errorf("containerSegment = %q, want %q", got, fullID+"-blue")
	}
}

func TestSaveCorruptStoredWithContainerLeavesFile(t *testing.T) {
	s, h := newTestServer(t)
	if err := writeService(s.dir, "api", "<<truncated"); err != nil {
		t.Fatal(err)
	}
	rec := postForm(h, "/save?t=testtoken", url.Values{"name": {"api"}, "curl": {"<<truncated"}, "container": {fullID}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if got, _ := readService(s.dir, "api"); got != "<<truncated" {
		t.Errorf("file changed: %q", got)
	}
}
