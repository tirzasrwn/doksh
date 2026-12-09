package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// sedWriteExec matches a sed e/w/W command inside a script argument, the
// classic way to execute or write while only reading a file.
var sedWriteExec = regexp.MustCompile(`(^|[^[:alpha:]])[ewW]([[:space:]]|$)`)

// awkSystem matches awk's system( builtin with optional whitespace before the
// parenthesis, which the literal "system(" check used to miss.
var awkSystem = regexp.MustCompile(`system[[:space:]]*\(`)

// read-only mode: default-deny allowlist of observation-only commands.
var readOnlyBins = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "grep": true,
	"egrep": true, "zgrep": true, "zcat": true, "sed": true, "awk": true,
	"jq": true, "wc": true, "sort": true, "uniq": true, "cut": true,
	"tr": true, "nl": true, "od": true, "xxd": true, "strings": true,
	"file": true, "stat": true, "du": true, "df": true, "find": true,
	"realpath": true, "readlink": true, "basename": true, "dirname": true,
	"diff": true, "cmp": true, "id": true, "whoami": true, "hostname": true,
	"uname": true, "date": true, "uptime": true, "free": true, "ps": true,
	"lsblk": true, "lsof": true, "ss": true, "netstat": true, "ip": true,
	"route": true, "journalctl": true, "dmesg": true, "printenv": true,
	"nproc": true, "getent": true, "tree": true, "which": true,
	"md5sum": true, "sha1sum": true, "sha256sum": true,
	"systemctl": true, "service": true, "docker": true, "kubectl": true,
}

// readOnlyError reports why cmd would change container state, or nil when it
// only observes. It is a best-effort gate, not a sandbox: the allowlist plus
// the shell-metacharacter ban, not a parser of every interpreter.
func readOnlyError(cmd string) error {
	if strings.TrimSpace(cmd) == "" {
		return errors.New("read-only mode: -cmd is required; the interactive shell needs -allow-write, and writes are the human's to run")
	}
	// Discarding or merging stderr changes nothing on the container, so it is
	// allowed; any remaining redirect still hits the ban below.
	cmd = strings.ReplaceAll(cmd, "2>/dev/null", "")
	cmd = strings.ReplaceAll(cmd, "2>&1", "")
	if i := strings.IndexAny(cmd, ";&><`\n\t"); i >= 0 {
		return fmt.Errorf("read-only mode: %q is not allowed", string(cmd[i]))
	}
	if strings.Contains(cmd, "$(") || strings.Contains(cmd, "${") {
		return errors.New("read-only mode: command substitution is not allowed")
	}
	if awkSystem.MatchString(cmd) || strings.Contains(cmd, "|getline") {
		return errors.New("read-only mode: interpreter escape is not allowed")
	}
	words, err := shellWords(cmd)
	if err != nil {
		return fmt.Errorf("read-only mode: %v", err)
	}
	for _, w := range words {
		if w != "|" && strings.HasPrefix(w, "|") {
			return errors.New("read-only mode: chained pipes are not allowed")
		}
	}
	var segment []string
	segments := [][]string{}
	for _, w := range words {
		if w == "|" {
			segments = append(segments, segment)
			segment = nil
			continue
		}
		segment = append(segment, w)
	}
	segments = append(segments, segment)
	for _, fields := range segments {
		if len(fields) == 0 {
			return errors.New("read-only mode: empty pipe segment")
		}
		bin := fields[0]
		if i := strings.LastIndex(bin, "/"); i >= 0 {
			bin = bin[i+1:]
		}
		if !readOnlyBins[bin] {
			return fmt.Errorf("read-only mode: %q is not on the read-only allowlist; hand this command to the human (they can run it with -allow-write)", bin)
		}
		if err := readOnlyArgs(bin, fields[1:]); err != nil {
			return err
		}
	}
	return nil
}

// shortFlag reports whether a is a single-dash option cluster, not the "-"
// stdin marker and not a long option.
func shortFlag(a string) bool {
	return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && a != "-"
}

// abbrevLong reports whether a is a long option whose name before "=" is a
// prefix of full (both written with the leading "--"). GNU getopt_long accepts
// any unambiguous abbreviation, so the gate must refuse the same spellings.
func abbrevLong(a, full string) bool {
	if !strings.HasPrefix(a, "--") || !strings.HasPrefix(full, "--") {
		return false
	}
	name := strings.TrimPrefix(a, "--")
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = name[:i]
	}
	return name != "" && strings.HasPrefix(strings.TrimPrefix(full, "--"), name)
}

// sedShort scans a single-dash sed flag cluster up to the first value-taking
// option (e, f, l). It returns the first dangerous flag (i or f) and any
// attached value after e or l, so attached script text is not read as flags.
func sedShort(a string) (bad byte, value string) {
	for i := 1; i < len(a); i++ {
		switch a[i] {
		case 'i', 'f':
			return a[i], ""
		case 'e', 'l':
			return 0, a[i+1:]
		}
	}
	return 0, ""
}

func readOnlyArgs(bin string, args []string) error {
	has := func(prefix string) bool {
		for _, a := range args {
			if strings.HasPrefix(a, prefix) {
				return true
			}
		}
		return false
	}
	switch bin {
	case "find":
		for _, a := range args {
			switch a {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fls", "-fprintf":
				return fmt.Errorf("read-only mode: find %s writes", a)
			}
		}
	case "sed":
		for _, a := range args {
			if strings.HasPrefix(a, "--") {
				if abbrevLong(a, "--in-place") {
					return errors.New("read-only mode: sed in-place edit writes files")
				}
				if abbrevLong(a, "--file") {
					return errors.New("read-only mode: sed -f runs a script this gate cannot read")
				}
				if i := strings.IndexByte(a, '='); i >= 0 && sedWriteExec.MatchString(a[i+1:]) {
					return errors.New("read-only mode: sed e/w command runs or writes")
				}
				continue
			}
			if shortFlag(a) {
				bad, value := sedShort(a)
				switch bad {
				case 'i':
					return errors.New("read-only mode: sed in-place edit writes files")
				case 'f':
					return errors.New("read-only mode: sed -f runs a script this gate cannot read")
				}
				if value != "" && sedWriteExec.MatchString(value) {
					return errors.New("read-only mode: sed e/w command runs or writes")
				}
				continue
			}
			if sedWriteExec.MatchString(a) {
				return errors.New("read-only mode: sed e/w command runs or writes")
			}
		}
	case "sort", "uniq":
		for _, a := range args {
			if (shortFlag(a) && strings.Contains(a, "o")) ||
				abbrevLong(a, "--output") || abbrevLong(a, "--compress-program") {
				return fmt.Errorf("read-only mode: %s %s writes or executes", bin, a)
			}
		}
	case "awk":
		for _, a := range args {
			if awkSystem.MatchString(a) || strings.Contains(a, "|getline") {
				return errors.New("read-only mode: interpreter escape is not allowed")
			}
			if (shortFlag(a) && strings.Contains(a, "f")) || abbrevLong(a, "--file") {
				return errors.New("read-only mode: awk -f loads a script this gate cannot read")
			}
			if strings.Contains(a, "|") || strings.Contains(a, "@load") || strings.Contains(a, "@include") {
				return errors.New("read-only mode: awk output pipe or include runs commands")
			}
		}
	case "xxd":
		files := 0
		for _, a := range args {
			if a == "-r" || strings.HasPrefix(a, "--revert") {
				return errors.New("read-only mode: xxd -r writes files")
			}
			if !strings.HasPrefix(a, "-") {
				files++
			}
		}
		// ponytail: option values count as file args, so `xxd -l 16 f` is
		// refused too. The gate errs closed; parsing xxd options is not worth it.
		if files > 1 {
			return errors.New("read-only mode: xxd input output writes a file")
		}
	case "date":
		if has("-s") || has("--set") {
			return errors.New("read-only mode: date -s sets the clock")
		}
	case "hostname":
		for _, a := range args {
			if (shortFlag(a) && strings.Contains(a, "F")) || abbrevLong(a, "--file") {
				return errors.New("read-only mode: hostname -F reads a file and renames the host")
			}
			if !strings.HasPrefix(a, "-") {
				return errors.New("read-only mode: hostname <name> renames the host")
			}
		}
	case "journalctl":
		for _, a := range args {
			if strings.HasPrefix(a, "--vacuum") || a == "--rotate" || a == "--flush" {
				return errors.New("read-only mode: journalctl maintenance changes logs")
			}
		}
	case "ip":
		for _, a := range args {
			switch a {
			case "set", "add", "del", "change", "flush", "replace":
				return errors.New("read-only mode: ip " + a + " changes the network")
			}
		}
	case "route":
		for _, a := range args {
			switch a {
			case "add", "del", "flush", "change", "replace":
				return errors.New("read-only mode: route " + a + " changes the network")
			}
		}
	case "dmesg":
		for _, a := range args {
			if strings.HasPrefix(a, "--console-level") || a == "-c" || a == "-C" || strings.HasPrefix(a, "--clear") || a == "--read-clear" {
				return errors.New("read-only mode: dmesg clears or changes kernel output")
			}
		}
	case "systemctl", "service":
		if !anyPrefix(args, "status", "show", "cat", "list-", "is-", "--version", "--help") {
			return fmt.Errorf("read-only mode: %s only allowed with status/show/cat/list/is- subcommands", bin)
		}
	case "docker", "kubectl":
		if !anyPrefix(args, "inspect", "logs", "ps", "stats", "images", "version", "info", "get", "describe", "top") {
			return fmt.Errorf("read-only mode: %s only allowed with read subcommands", bin)
		}
	}
	return nil
}

func anyPrefix(args []string, prefixes ...string) bool {
	for _, a := range args {
		for _, p := range prefixes {
			if strings.HasPrefix(a, p) {
				return true
			}
		}
	}
	return false
}

// options is the flag posture shared by the gates; the flag wiring lives in
// main.go (Task 3).
type options struct {
	cmd        string
	allowWrite bool
}

// guardReadOnly is the default posture: observation only. Changing the
// container needs an explicit -allow-write from the human.
func (o options) guardReadOnly() error {
	if o.allowWrite {
		return nil
	}
	return readOnlyError(o.cmd)
}

// shellWords splits a shell command line into words, honoring quotes,
// escapes, and $'..' ANSI-C strings. Ported from portsh/curl.go.
func shellWords(input string) ([]string, error) {
	var words []string
	var current strings.Builder
	var quote rune
	escaped := false
	active := false
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if escaped {
			if r == '\n' {
				escaped = false
				continue
			}
			current.WriteRune(r)
			escaped = false
			active = true
			continue
		}
		if quote == '\'' {
			if r == '\'' {
				quote = 0
			} else {
				current.WriteRune(r)
			}
			active = true
			continue
		}
		if quote == '"' {
			if r == '"' {
				quote = 0
			} else if r == '\\' {
				escaped = true
			} else {
				current.WriteRune(r)
			}
			active = true
			continue
		}
		switch {
		case r == '\\':
			escaped = true
			active = true
		case r == '$' && i+1 < len(runes) && runes[i+1] == '\'':
			i += 2 // consume $'
			for i < len(runes) && runes[i] != '\'' {
				if runes[i] == '\\' && i+1 < len(runes) {
					if runes[i+1] == '\n' {
						i += 2 // line continuation
						continue
					}
					i++
					switch runes[i] {
					case 'n':
						current.WriteRune('\n')
					case 't':
						current.WriteRune('\t')
					case 'r':
						current.WriteRune('\r')
					case '\\':
						current.WriteRune('\\')
					case '\'':
						current.WriteRune('\'')
					case '"':
						current.WriteRune('"')
					case '0':
						current.WriteRune(0)
					case 'x':
						hi, okHi := hexValue(runes, i+1)
						lo, okLo := hexValue(runes, i+2)
						if okHi && okLo {
							current.WriteByte(byte(hi<<4 | lo))
							i += 2
						} else {
							current.WriteRune('\\')
							current.WriteRune('x')
						}
					default:
						current.WriteRune('\\')
						current.WriteRune(runes[i])
					}
					i++
					continue
				}
				current.WriteRune(runes[i])
				i++
			}
			if i >= len(runes) {
				return nil, errors.New("unterminated quote")
			}
			active = true
		case r == '\'' || r == '"':
			quote = r
			active = true
		case unicode.IsSpace(r):
			if active {
				words = append(words, current.String())
				current.Reset()
				active = false
			}
		default:
			current.WriteRune(r)
			active = true
		}
	}
	if escaped {
		return nil, errors.New("unfinished escape sequence")
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	if active {
		words = append(words, current.String())
	}
	return words, nil
}

func hexValue(runes []rune, i int) (int, bool) {
	if i >= len(runes) {
		return 0, false
	}
	switch r := runes[i]; {
	case r >= '0' && r <= '9':
		return int(r - '0'), true
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10, true
	case r >= 'A' && r <= 'F':
		return int(r-'A') + 10, true
	}
	return 0, false
}
