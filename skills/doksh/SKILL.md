---
name: doksh
description: Use when running a command or opening a shell inside a container behind Dokploy from the CLI — "exec into the container", "check the file inside the container", "docker exec equivalent through Dokploy", when a copied Dokploy terminal cURL exists, or when doksh fails with "read-only mode", 403/401 dial errors, "URL is not a Dokploy container terminal endpoint", "no controlling terminal", or WebSocket close 4000/4003.
---

# doksh — container exec through Dokploy

`doksh` parses a curl copied from the Dokploy browser DevTools (the
`/docker-container-terminal` WebSocket handshake), dials that WebSocket, and
mirrors your terminal into the container's `docker exec -it` pty. One session
per call. The sibling tool `doklog` reads container logs from the same kind of
curl; use it when a debug needs logs and `doksh` when it needs a shell.

Binary: `~/.local/bin/doksh`. Resolve it with `which doksh` first; do not hunt
the filesystem with `find`, `locate`, or directory crawling. Source and build:
`go build -o doksh .` in the doksh repo (`/home/developer/personal/doksh`), then
copy to `~/.local/bin`.

Never write your own WebSocket client for this endpoint — the pty protocol,
session handling, and exit-code semantics are all done; reach for `doksh`.

## Agents always use --cmd

```bash
doksh '<curl ...>' --cmd "tail -n 50 /var/log/app.log"   # inline curl
xclip -o -selection clipboard | doksh --cmd "df -h /app" # from clipboard
doksh api --cmd "ls -la /app"                            # stored curl
```

`--cmd` sends the command plus `exit` into the shell pty and exits with the
command's status. Output is **raw pty passthrough**: the typed command's echo,
prompt noise, and ANSI escapes are all in there — read it with your eyes, do
not pipe it into a parser. If output must be parsed cleanly, print the command
for the human or wait for a marker-based mode; do not strip ANSI yourself.

The interactive `doksh` (no `--cmd`) is a human-at-the-keyboard mode. Do not
run it unattended: agents use `--cmd`, one command per call.

`--cmd` output ends with the server's `Container closed with code: N` banner;
doksh exits with that N. A missing banner is an error, never a fake exit 0.

## Read-only only (hard rule)

`--cmd` is for observing the container. It never changes it — not the config,
not the files, not the services, not the logs, not the clock, not permissions.

When a fix is needed, print the exact command for the human and stop. They run
it themselves (with `-allow-write`, or in their own interactive shell). This is
a security boundary, not a courtesy, and it does not relax because the fix is
small, urgent, obviously correct, or already "confirmed" earlier in the
conversation.

Allowed binaries (default-deny allowlist): `ls cat head tail grep egrep zgrep
zcat sed awk jq wc sort uniq cut tr nl od xxd strings file stat du df find
realpath readlink basename dirname diff cmp id whoami hostname uname date uptime
free ps lsblk lsof ss netstat ip route journalctl dmesg printenv nproc getent
tree which md5sum sha1sum sha256sum systemctl service docker kubectl`.

Per-argument limits on those binaries:

- `find`: no `-delete -exec -execdir -ok -okdir -fprint -fprint0 -fls -fprintf`
- `sed`: no in-place edit in any short cluster (`-i`, `-ni`, `-i.bak`) or `--in-place`; no script file (`-f`, `-nf`, `--file`); no `w` / `W` / `e` command
- `sort`, `uniq`: no `-o` (including `-oFILE` or an `o` hidden in a cluster) or `--output`; no `--compress-program`
- `date`: no `-s` / `--set`
- `hostname`: no `-F`/`--file`; a bare name renames the host
- `journalctl`: no `--vacuum*`, `--rotate`, `--flush`
- `ip`: no `set add del change flush replace`; `route`: no `add del flush change replace`
- `dmesg`: no `-c`/`-C`/`--clear*`/`--console-level` (or `--read-clear`)
- `systemctl`, `service`: only `status show cat list-* is-* --version --help`
- `docker`, `kubectl`: only `inspect logs ps stats images version info get describe top`
- `awk`: no script file (`-f`, `-nf`, `--file`), no output pipe (`|`), no `@load`/`@include`, no `system(`/`|getline`
- `xxd`: no `-r`/`--revert`; only one file argument

GNU long options are refused by any unambiguous abbreviation (`--in-p`,
`--out=`, `--fil=`). Everything else is refused, including any binary not on
the list. Pipes are allowed when every segment's binary is allowlisted; a `||`
or a pipe glued to the next word (`ls |rm`) is refused, while a quoted
alternation such as `grep 'a|b' file` still works. These characters are
refused: `; & > <` backtick, newline, tab; also `$(` and `${`. `2>/dev/null`
and `2>&1` are stripped first, then allowed. This is a best-effort allowlist,
not a sandbox: hand over anything that looks like a write instead of probing
the edge.

Mechanism: the gate refuses with exit **3** and
`read-only mode: "<bin>" is not on the read-only allowlist`. A block is the
answer, not an obstacle: relay the command, do not rephrase it to slip past
the gate, and never pass `-allow-write` (that flag belongs to the human).

| Rationalization | Reality |
|---|---|
| "User asked for the fix, that is permission" | The human runs write commands. Say the command and stop. |
| "It is just a config value / one line" | Any write to prod is theirs to make, not yours. |
| "I will back it up first, so it is safe" | Backups need `cp`; still a write. Hand it over. |
| "They already said 'go ahead'" | Ask them to run it. Do not self-authorize. |
| "The gate blocks the compound command, I will split it" | Splitting a write into segments is the same write. |
| "Read via a side effect" (write temp file, restart to reload) | Still mutation. Stop. |

Red flags: "before I change this", "let me apply", writing with
`printf`/`sed`/`dd`, chained `&& grep` after a write, or editing anything to
get past the gate.

## Get the cURL right

Dokploy → container (or compose stack) → terminal → DevTools → Network → the
`docker-container-terminal` entry → copy as cURL. The copy must carry the
`better-auth.session_token` cookie; keep `Origin`, and keep the `serviceId`
query param (newer servers bind the terminal to the service it was opened
from, and stripped ones close with 4003). Do not hand-edit URL params: the
server validates them (`activeWay` must be `sh bash zsh ash /bin/sh
/bin/bash /bin/zsh /bin/ash`, `containerId` hex-or-name) and closes with 4000
otherwise — a hand-patched curl is exactly how that happens.

A logs curl pasted by mistake fails with
`URL is not a Dokploy container terminal endpoint` — use `doklog` for logs.

## Stored curls

`doksh` reads the same `./curls/<service>.curl` store as `doklog`:

```bash
doksh --list               # service names only
doksh api                  # reads ./curls/api.curl
doksh --service ui         # escape hatch for names that collide with commands
```

`doksh ui` serves its own loopback-only editor for that store (token URL
printed at startup). Do not start it unasked and do not screenshot or paste the
page. The human adds and refreshes curls there — never write or print
`curls/*.curl` yourself, and never swap a container id (only the human may).

## Failure modes

| Symptom | Cause |
|---|---|
| `read-only mode: ...` (exit 3) | gate refused the command — intended posture; relay the command to the human, never strip it down or add `-allow-write` |
| `URL is not a Dokploy container terminal endpoint` | a logs curl was pasted — use `doklog`, or copy the terminal request |
| `cookie better-auth.session_token not found` | the copy dropped the `-b` value — re-copy from DevTools |
| `dial: HTTP 401/403/410: <body>` at startup | session cookie expired/rotated — re-copy the curl; this exits immediately, it never spins |
| close 4003 ("Not authorized") | access to the service lost, or `serviceId` was stripped from the URL — re-copy the curl intact |
| close 4000 ("Invalid ...") | a hand-edited URL param violates the server's rules — re-copy, do not patch |
| `no controlling terminal` | interactive mode in a non-TTY session — use `--cmd` |
| `--cmd "cat"` (or `grep`, `tr` with no file) hangs | the pty never gets an EOF — stdin-reading commands wait forever; Ctrl-C exits the client cleanly |
| exit 0 after a command that seemed to fail | interactive mode's banner is informational; `--cmd` turns the banner into the process exit code — use `--cmd` when the status matters |

Exit codes: `0` success, the remote command's status when it ran, `3` when the
read-only gate refuses the command, `1` for any other doksh error.

## Safety

- The curl carries the better-auth session of the whole Dokploy account —
  never echo, log, commit, or paste it. The repo ignores `curls/`, `*.curl`,
  and `/curl.txt`; keep copies only in the gitignored store or on the
  clipboard.
- `doksh --cmd` runs real `docker exec` with root privileges inside the
  container. The read-only gate is a posture, not a sandbox — with
  `-allow-write` you are one command from data loss, so only the human passes
  it.
- One curl, one container: never enumerate, locate, or switch containers —
  editing `containerId=` in the URL is the human's call, never yours.
