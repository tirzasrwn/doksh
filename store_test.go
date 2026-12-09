package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidServiceName(t *testing.T) {
	good := []string{"api", "worker-2", "svc.web", "a", strings.Repeat("a", 64)}
	bad := []string{"", "A", "a/b", "../x", "..", ".hidden", "a b", strings.Repeat("a", 65)}
	for _, n := range good {
		if !validServiceName(n) {
			t.Errorf("validServiceName(%q) = false, want true", n)
		}
	}
	for _, n := range bad {
		if validServiceName(n) {
			t.Errorf("validServiceName(%q) = true, want false", n)
		}
	}
}

func TestWriteListReadDelete(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "curls")
	if err := writeService(dir, "worker", "curl 'https://h/y'\n"); err != nil {
		t.Fatalf("writeService: %v", err)
	}
	if err := writeService(dir, "api", "curl 'https://h/x'\n"); err != nil {
		t.Fatalf("writeService: %v", err)
	}
	st, err := os.Stat(filepath.Join(dir, "api.curl"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %o, want 600", st.Mode().Perm())
	}
	di, err := os.Stat(dir)
	if err != nil || di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, err = %v, want 700", di.Mode().Perm(), err)
	}

	names, err := listServices(dir)
	if err != nil {
		t.Fatalf("listServices: %v", err)
	}
	if got := strings.Join(names, ","); got != "api,worker" {
		t.Errorf("names = %q, want %q", got, "api,worker")
	}

	got, err := readService(dir, "api")
	if err != nil || got != "curl 'https://h/x'\n" {
		t.Errorf("readService = %q, %v", got, err)
	}

	if err := writeService(dir, "api", "curl 'https://h/x2'\n"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got, _ := readService(dir, "api"); got != "curl 'https://h/x2'\n" {
		t.Errorf("updated read = %q", got)
	}

	if err := deleteService(dir, "api"); err != nil {
		t.Fatalf("deleteService: %v", err)
	}
	if _, err := readService(dir, "api"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("read after delete err = %v, want os.ErrNotExist", err)
	}
}

func TestListMissingDir(t *testing.T) {
	names, err := listServices(filepath.Join(t.TempDir(), "nope"))
	if err != nil || names != nil {
		t.Errorf("listServices = %v, %v, want nil, nil", names, err)
	}
}

func TestServicePathRejectsTraversal(t *testing.T) {
	if _, err := servicePath("curls", "../x"); err == nil {
		t.Error("servicePath accepted ../x")
	}
}

func initGitRepo(t *testing.T, root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
}

func TestGitStoreStatusNested(t *testing.T) {
	root := t.TempDir()
	initGitRepo(t, root)
	nested := filepath.Join(root, "svc", "api", "curls")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	st, ok := gitStoreStatus(nested)
	if !ok {
		t.Fatal("gitStoreStatus not ok inside a repo")
	}
	if st.Ignored {
		t.Error("Ignored = true before any ignore rule")
	}
	if want := filepath.Join("svc", "api", "curls"); st.RelPath != want {
		t.Errorf("RelPath = %q, want %q", st.RelPath, want)
	}
	if err := appendGitignore(st.TopLevel, st.RelPath); err != nil {
		t.Fatalf("appendGitignore: %v", err)
	}
	st2, ok := gitStoreStatus(nested)
	if !ok || !st2.Ignored {
		t.Error("Ignored = false after appendGitignore")
	}
	b, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "svc/api/curls/") != 1 {
		t.Errorf(".gitignore = %q, want one svc/api/curls/ line", b)
	}
	if err := appendGitignore(st.TopLevel, st.RelPath); err != nil {
		t.Fatalf("second appendGitignore: %v", err)
	}
	b, _ = os.ReadFile(filepath.Join(root, ".gitignore"))
	if strings.Count(string(b), "svc/api/curls/") != 1 {
		t.Errorf("duplicate line after second append: %q", b)
	}
}

func TestGitStoreStatusOutsideRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "curls")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok := gitStoreStatus(dir); ok {
		t.Error("ok = true outside a git repo, want false")
	}
}

func TestGitStoreStatusIgnoredWithoutStoreDir(t *testing.T) {
	root := t.TempDir()
	initGitRepo(t, root)
	nested := filepath.Join(root, "svc", "api")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("svc/api/curls/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, ok := gitStoreStatus(filepath.Join(nested, "curls"))
	if !ok || !st.Ignored {
		t.Errorf("Ignored = %v, ok = %v; want true, true for an existing rule and a missing store dir", st.Ignored, ok)
	}
}
