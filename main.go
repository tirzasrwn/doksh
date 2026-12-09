package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const usage = `doksh -- open an interactive shell in a Dokploy container from a copied curl command.

Paste any curl you capture from the Dokploy browser DevTools (the
/docker-container-terminal WebSocket handshake) and doksh extracts the URL,
cookies, and Origin, then attaches your terminal to the container shell. No
login flow, no config file -- re-paste the curl when the better-auth session
rotates.

Usage:
  doksh [flags] <curl-command>
  doksh [flags] <service>
  doksh --service <name>
  doksh --list
  doksh ui [--addr 127.0.0.1:0] [--no-open]
  copy curl to clipboard | doksh

Flags:
  --cmd CMD     run CMD in the container shell and exit with its status
                (output is raw pty passthrough: echo, prompt, ANSI escapes)
  -allow-write  allow commands that change the container (default gate is
                a read-only allowlist; refused commands exit 3)
  --list        list stored service names (uses curls/<name>.curl in $PWD)
  --service     use the stored curl for this name
  -h            show this help

Flags may appear before or after the service name or curl command.

Examples:
  doksh 'curl --url "wss://dokploy.example.com/docker-container-terminal?containerId=50d...&activeWay=sh&serviceId=..." \
    -H "Origin: https://dokploy.example.com" \
    -b "better-auth.session_token=..."'
  xclip -o -selection clipboard | doksh
  doksh api
  doksh api --cmd "ls -la /app"
  doksh ui
`

func main() {
	if len(os.Args) > 1 && os.Args[1] == "ui" {
		if err := runUI(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "doksh:", err)
			os.Exit(1)
		}
		return
	}

	list := flag.Bool("list", false, "list stored service names")
	service := flag.String("service", "", "use the stored curl for this service name")
	cmdFlag := flag.String("cmd", "", "run a command in the container shell instead of an interactive session, and exit with its status")
	allowWrite := flag.Bool("allow-write", false, "allow commands that change the container (default is a read-only gate)")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.CommandLine.Parse(reorderArgs(os.Args[1:]))

	if *list {
		if err := printServices(os.Stdout, defaultStoreDir); err != nil {
			fmt.Fprintln(os.Stderr, "doksh:", err)
			os.Exit(1)
		}
		return
	}

	if flag.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "doksh: too many arguments")
		flag.Usage()
		os.Exit(2)
	}

	// Gate first (portsh order): a refused command is exit 3 before any
	// session is attempted. The gate is --cmd-only; the interactive shell is
	// the human at the keyboard and stays ungated, unlike portsh.
	if *cmdFlag != "" {
		guard := options{cmd: *cmdFlag, allowWrite: *allowWrite}
		if err := guard.guardReadOnly(); err != nil {
			fmt.Fprintln(os.Stderr, "doksh:", err)
			os.Exit(3)
		}
	}

	var input, source string
	switch {
	case *service != "" && flag.NArg() == 1:
		fmt.Fprintln(os.Stderr, "doksh: give either --service or a positional argument, not both")
		os.Exit(2)
	case *service != "":
		text, err := readService(defaultStoreDir, *service)
		source, _ = servicePath(defaultStoreDir, *service)
		if err != nil {
			fmt.Fprintln(os.Stderr, "doksh: no stored curl for", strconv.Quote(*service)+";", "run doksh --list or doksh ui")
			os.Exit(1)
		}
		input = text
	case flag.NArg() == 1:
		text, src, err := resolveInputArg(flag.Arg(0), defaultStoreDir)
		source = src
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(os.Stderr, "doksh: no stored curl for", strconv.Quote(flag.Arg(0))+";", "run doksh --list or doksh ui")
			} else {
				fmt.Fprintln(os.Stderr, "doksh:", err)
			}
			os.Exit(1)
		}
		input = text
	default:
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(os.Stderr, "doksh: read stdin:", err)
			os.Exit(1)
		}
		input = string(b)
	}
	input = strings.TrimSpace(input)
	if input == "" {
		fmt.Fprintln(os.Stderr, "doksh: no curl command provided")
		flag.Usage()
		os.Exit(2)
	}

	req, err := parseInput(input, source)
	if err != nil {
		fmt.Fprintln(os.Stderr, "doksh:", err)
		os.Exit(1)
	}
	if err := prepareTerminalRequest(req); err != nil {
		fmt.Fprintln(os.Stderr, "doksh:", err)
		os.Exit(1)
	}

	if *cmdFlag != "" {
		code, err := runCommand(context.Background(), req, req.Params, *cmdFlag, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, "doksh:", err)
			os.Exit(1)
		}
		os.Exit(code)
	}

	if err := attach(context.Background(), req, req.Params); err != nil {
		fmt.Fprintln(os.Stderr, "doksh:", err)
		os.Exit(1)
	}
}

// reorderArgs moves doksh's own flags, and the values they consume, ahead of
// positional arguments so flags may follow the service name or curl command.
// Unknown flags, and single-token curl commands, are left untouched.
func reorderArgs(args []string) []string {
	flags := make([]string, 0, len(args))
	pos := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !isDokshFlag(arg) {
			pos = append(pos, arg)
			continue
		}
		flags = append(flags, arg)
		if strings.Contains(arg, "=") || isBoolFlag(arg) || i+1 == len(args) {
			continue
		}
		i++
		flags = append(flags, args[i])
	}
	return append(flags, pos...)
}

func isDokshFlag(arg string) bool {
	if len(arg) < 2 || arg[0] != '-' {
		return false
	}
	switch flagName(arg) {
	case "list", "service", "h", "help", "cmd", "allow-write":
		return true
	}
	return false
}

func isBoolFlag(arg string) bool {
	switch flagName(arg) {
	case "list", "h", "help", "allow-write":
		return true
	}
	return false
}

func flagName(arg string) string {
	name := strings.TrimLeft(arg, "-")
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = name[:i]
	}
	return name
}

// resolveInputArg returns an inline curl unchanged, otherwise reads the stored
// curl for a service name in dir.
func resolveInputArg(arg, dir string) (text, source string, err error) {
	trimmed := strings.TrimSpace(arg)
	if strings.HasPrefix(strings.ToLower(trimmed), "curl") {
		return trimmed, "", nil
	}
	text, err = readService(dir, trimmed)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("no stored curl for %q: %w", trimmed, err)
		}
		return "", "", err
	}
	source, _ = servicePath(dir, trimmed)
	return text, source, nil
}

// parseInput parses a curl, naming the file when it came from the store.
func parseInput(text, source string) (*Request, error) {
	req, err := parseCurl(text)
	if err != nil {
		if source != "" {
			return nil, fmt.Errorf("%s: %w", source, err)
		}
		return nil, err
	}
	return req, nil
}

// printServices writes stored service names, one per line, never contents.
func printServices(w io.Writer, dir string) error {
	names, err := listServices(dir)
	if err != nil {
		return err
	}
	for _, n := range names {
		if _, err := fmt.Fprintln(w, n); err != nil {
			return err
		}
	}
	return nil
}
