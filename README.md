# doksh

`doksh` opens an interactive shell in a Docker container through Dokploy's
`/docker-container-terminal` WebSocket endpoint. It consumes the terminal cURL
command copied from the Dokploy browser interface, the same way `doklog`
consumes a logs cURL and `portsh` consumes an exec cURL. Short-lived auth
values are supplied without storing them in configuration.

## Requirements

- Go 1.25 or newer
- A Dokploy account with access to the target container's terminal
- Linux or a system providing `/dev/tty`

## Build

```sh
go build -o doksh .
```

## Usage

1. Open a container's terminal in the Dokploy dashboard.
2. Open the browser developer tools and select the **Network** tab (WebSockets
   or Fetch/XHR both work).
3. Connect to the terminal and find the `wss://.../docker-container-terminal`
   request.
4. Right-click it and choose **Copy** -> **Copy as cURL**.
5. Pipe or paste the copied cURL command into `doksh`:

```sh
xclip -selection clipboard -out | ./doksh
./doksh 'curl --url "wss://dokploy.example.com/docker-container-terminal?containerId=...&activeWay=sh&cols=93&rows=17&serviceId=..." ...'
./doksh < request.curl
```

The pasted curl **is the whole handshake** — URL, cookies, headers. `doksh`
re-dials the WebSocket itself, raw-modes the local terminal, and mirrors
keystrokes into the server-side `docker exec -it` pty. A shell prompt appears;
`exit` closes the session and `doksh` exits 0.

Keep `serviceId` in the URL: current Dokploy servers bind the terminal to the
service it was opened from, and stripping it can be refused with
`ws.close(4003, "Not authorized")`.

## Stored services and the shared editor

`doksh` reads the same `./curls/<service>.curl` store layout as `doklog`:

```sh
doksh api                         # runs curls/api.curl
doksh --service api               # same, explicit
doksh ui                          # local browser editor for the same store
```

Save the terminal curl (not the logs curl) under `curls/<service>.curl`;
`doksh` refuses a `/docker-container-logs` URL. `curls/` holds live
credentials and is gitignored, together with `*.curl` and `/curl.txt`.

`doksh ui` serves an editor for the store — no other binary needed:

```sh
doksh ui                       # prints http://127.0.0.1:<port>/?t=<token>, opens a browser
doksh ui -no-open              # print the URL only
doksh ui -addr 127.0.0.1:8080  # fixed loopback port
```

It binds loopback only (a non-loopback `-addr` is refused), every request
needs the per-run token, and the page lists, edits, adds, and deletes
`curls/<service>.curl`. The page never contacts Dokploy.

## Terminal behaviour

- **Initial size.** The URL's `cols`/`rows` are replaced with the local
  terminal size at connect time.
- **Resize.** `SIGWINCH` sends a `{"type":"resize","cols":N,"rows":N}` frame;
  the Dokploy server resizes its pty (`parseResizeMessage`).
- **Input.** Keystrokes are sent as binary frames (`ptyProcess.write(...)` on
  the server). Ctrl-C therefore reaches the remote shell, not `doksh`.
- **Exit.** The server prints `Container closed with code: N` and closes the
  socket; `doksh` treats that as a normal exit.

## Notes and safety

- A copied curl carries the `better-auth.session_token` cookie — a full Dokploy
  account, not a scoped token. Do not commit it: when the session rotates,
  paste a fresh curl again (or edit it in `doksh ui`).
- The terminal endpoint runs `docker exec -it` with root privileges inside the
  container. Only paste curls for containers you manage.
- `-k`/`--insecure` in the pasted curl disables TLS verification and stays
  disabled; prefer a host whose certificate you trust.
- The `activeWay` URL param must be one of `sh bash zsh ash /bin/sh /bin/bash
  /bin/zsh /bin/ash` (the server's own list); anything else is refused
  locally.

Non-interactive one-shot commands are built in:

```sh
./doksh api --cmd "ls -la /app"                    # stored terminal curl
xclip -o | ./doksh --cmd "df -h /app"              # pasted curl
```

`--cmd` sends `cmd` into the existing `docker exec` shell followed by `exit`,
passes everything back raw (the typed command's echo, prompt noise, and ANSI
escapes are included — a pty has no separate stdout), and exits with the
status reported in the server's `Container closed with code: N` banner; if the
session ends without that banner, the run errors instead of silently exiting 0.

## Read-only by default in --cmd

`--cmd` runs observation commands unless you pass `-allow-write`. The
default-deny allowlist is `ls cat head tail grep egrep zgrep zcat sed awk jq
wc sort uniq cut tr nl od xxd strings file stat du df find realpath readlink
basename dirname diff cmp id whoami hostname uname date uptime free ps lsblk
lsof ss netstat ip route journalctl dmesg printenv nproc getent tree which
md5sum sha1sum sha256sum systemctl service docker kubectl`, with per-argument
limits: no `find -delete/-exec`, no `sed -i`/`-f` or `e`/`w` script commands, no
`sort/uniq -o`, no `date -s`, no bare `hostname <name>`, no `journalctl --vacuum/--rotate/--flush`,
no `ip set/add/del/change/flush/replace`, `systemctl`/`service` only
status/show/cat/list-/is-, and `docker`/`kubectl` only read verbs.

Chaining (`; && || &`), a `||` or a pipe glued to the next command (`ls |rm`),
redirection (`< >`), command substitution (backtick, `$( )`, `${ }`),
`system(`/`|getline` are refused; pipes are fine when every segment is
allowlisted, and `2>/dev/null` / `2>&1` are stripped before the check.

```sh
./doksh api --cmd "rm -rf /app"   # exit 3, blocked
./doksh api --cmd "sed -i 's/a/b/' /app/c.yaml" -allow-write
```

A refused command exits **3** (like portsh) with a `read-only mode: ...`
message; a `-allow-write` run exits with the command's own status. The gate is
best effort, not a sandbox: it is a default-deny allowlist plus a
shell-metacharacter ban. The interactive shell is not gated — it is a human at
a keyboard.

## Test

```sh
go test ./...
go vet ./...
```

## License

GNU General Public License, version 2. See [LICENSE](LICENSE).
