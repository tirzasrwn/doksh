package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	defaultStoreDir  = "curls"
	serviceNameRegex = `^[a-z0-9][a-z0-9._-]{0,63}$`
)

var serviceNameRE = regexp.MustCompile(serviceNameRegex)

func validServiceName(name string) bool {
	return serviceNameRE.MatchString(name)
}

func servicePath(dir, name string) (string, error) {
	if !validServiceName(name) {
		return "", fmt.Errorf("invalid service name %q", name)
	}
	return filepath.Join(dir, name+".curl"), nil
}

func listServices(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".curl")
		if !ok || !e.Type().IsRegular() || !validServiceName(name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func readService(dir, name string) (string, error) {
	path, err := servicePath(dir, name)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func writeService(dir, name, curlText string) error {
	path, err := servicePath(dir, name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if tmp != "" {
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.WriteString(curlText); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	tmp = ""
	return nil
}

func deleteService(dir, name string) error {
	path, err := servicePath(dir, name)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

type gitStore struct {
	TopLevel string
	RelPath  string
	Ignored  bool
}

// gitStoreStatus reports whether storeAbs is ignored by git. ok is false when
// git is missing, the path is outside a repo, or git errors.
func gitStoreStatus(storeAbs string) (gitStore, bool) {
	abs, err := filepath.Abs(storeAbs)
	if err != nil {
		return gitStore{}, false
	}
	if _, err := exec.LookPath("git"); err != nil {
		return gitStore{}, false
	}
	// The store may not exist yet; run git from the nearest existing ancestor.
	runDir := abs
	for {
		if fi, err := os.Stat(runDir); err == nil && fi.IsDir() {
			break
		}
		parent := filepath.Dir(runDir)
		if parent == runDir {
			return gitStore{}, false
		}
		runDir = parent
	}
	out, err := exec.Command("git", "-C", runDir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return gitStore{}, false
	}
	top := strings.TrimSpace(string(out))
	rel, err := filepath.Rel(top, abs)
	if err != nil {
		return gitStore{}, false
	}
	st := gitStore{TopLevel: top, RelPath: rel}
	err = exec.Command("git", "-C", top, "check-ignore", "-q", "--no-index", "--", rel+"/").Run()
	if err == nil {
		st.Ignored = true
		return st, true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return st, true
	}
	return gitStore{}, false
}

// appendGitignore adds relPath + "/" to the repo's top-level .gitignore once.
func appendGitignore(topLevel, relPath string) error {
	line := filepath.ToSlash(relPath) + "/"
	path := filepath.Join(topLevel, ".gitignore")
	content := ""
	if b, err := os.ReadFile(path); err == nil {
		content = string(b)
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += line + "\n"
	return os.WriteFile(path, []byte(content), 0o644)
}
