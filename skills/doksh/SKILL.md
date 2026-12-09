---
name: doksh
description: Use when exec-ing into a container behind Dokploy with the doksh CLI (docker exec over a WebSocket from a copied curl) — opening an interactive shell, running one command with --cmd, the read-only allowlist gate with -allow-write, refused commands (exit 3), dial rejections like HTTP 401/403, or WebSocket close 4000/4003.
---

# doksh — Dokploy container shell from a copied curl

`doksh` lives in this repo: it parses a curl copied from the Dokploy browser
DevTools (the `/docker-container-terminal` WebSocket handshake), then mirrors
your terminal into that container's `docker exec -it` pty. Unlike `doklog` the
socket is read-write: keystrokes go in, pty output comes out.

Install elsewhere: `cp -r skills/doksh ~/.config/opencode/skills/` (personal
skill, all projects). To use straight from this repo, add
`"skills": {"paths": ["skills"]}` to `opencode.json`.

## Hard rule: one curl, one container

The curl you were given is the **only** container you may exec into. Never
enumerate, locate, or switch containers on your own — no `docker ps -a`, no
Dokploy UI listing, no editing `containerId=` in the URL, no guessing IDs.
Debugging that spans several services means asking your human partner for each
one: "send me the curl for service <X>". They pick the container and hand you
its curl.

## Get the curl

1. Dokploy → container (or compose stack) → terminal → DevTools → Network →
   the `docker-container-terminal` entry → copy as cURL. It must carry cookie
   `better-auth.session_token`; keep `Origin` and the `serviceId` query param
   (newer servers bind the terminal to the service it was opened from and
   close other connections with 4003).
2. Resolve the binary with `which doksh` first; do not hunt the filesystem
   with `find`, `locate`, or directory crawling. Build only if missing:
   `go build -o doksh .` (then `cp doksh ~/.local/bin`).
3. Run:

```bash
doksh '<curl ...>'                  # interactive shell; exit leaves doksh at code 0
xclip -o -selection clipboard | doksh
doksh api                           # interactive, via ./curls/api.curl
```

## One command: --cmd and the read-only gate

```bash
doksh api --cmd "ls -la /app"       # runs the command, exits with its status
```

- `--cmd` output is **raw pty passthrough**: the typed command's echo, shell
  prompt noise, and ANSI escapes are all in there. It is for eyes, not for
  parsing. The exit status comes from the server's `Container closed with
  code: N` banner.
- The command is checked against a **default-deny read-only allowlist**
  (observation only: `ls cat head tail grep sed awk jq find ps df journalctl
  systemctl status docker/kubectl inspect|logs|ps ...`). Chaining, redirects
  (except `2>/dev/null` / `2>&1`), substitution (`$( )`, backticks), and a
  per-bin write list (`sed -i`, `find -delete`, `sort -o`, `awk system()`,
  `date -s`, ...) are refused.
- A refused command exits **3** with `read-only mode: ...` — that is expected
  behavior, not a failure of the tool. Writes need the human's explicit
  `-allow-write` (also code 3 → otherwise the command's status). The gate also
  refuses sed's `e`/`W` script commands and `-f` script files, not just `-i`.

```bash
doksh api --cmd "rm -rf /build" -allow-write   # human's call, not the agent's
```

The gate is best effort, not a sandbox: allowlist + metachar ban. The
interactive shell is **not** gated — it is a human at a keyboard.

## Stored curls

Curls live in `./curls/<service>.curl` in the project directory. The human
adds or refreshes them through `doksh ui`; you never edit those files and
never print their contents — they are live credentials.

```bash
doksh --list               # service names only
doksh api                  # reads ./curls/api.curl
doksh --service ui         # escape hatch for names that collide with commands
```

`doksh ui` is a loopback-only page (`http://127.0.0.1:<port>/?t=<token>`) for
the human to paste or replace a curl after a container is redeployed. Do not
start it unasked, and do not run it in a non-interactive session where the
human cannot reach the printed URL. A stored curl that fails to parse: report
the file path and ask the human to refresh it in `doksh ui` — do not hand-edit
it. Only the human may replace `containerId=`; the agent never does that.

## Failure modes

| Symptom | Cause |
|---|---|
| `read-only mode: ...` (exit 3) | gate refused the `--cmd` command — intended posture; show it to the human or ask for `-allow-write` |
| `no controlling terminal` | run without a tty — use `--cmd` for one-shots |
| `cookie better-auth.session_token not found` | curl copy incomplete or wrong `-b` value |
| `URL is not a Dokploy container terminal endpoint` | a logs curl was pasted — use `doklog` for logs, or copy the terminal request |
| `dial: HTTP 401/403/410: <body>` at startup | session cookie expired/rotated — recopy the curl; this exits immediately, it never spins |
| close 4003 ("Not authorized") | session lost access to the service, or `serviceId` was stripped from the URL — re-copy the curl intact |
| close 4000 ("Invalid ...") | a hand-edited URL param violates the server's rules (`activeWay` shell list, `containerId` format) |
| `Container closed with code: N` printed, doksh exits 0 even after a failing command | that banner is the *interactive* session's exit message; `--cmd` turns it into a process exit code automatically |
| `--cmd "cat"` (or `grep`, `tr` with no file) hangs | the pty never gets an EOF — stdin-reading commands wait forever; Ctrl-C exits the client cleanly |

## Safety

- Never echo, commit, or paste the `better-auth.session_token` cookie or the
  full stored curl into chat, logs, or issues. Keep the stored curl under
  `curls/` (gitignored) or pipe it from the clipboard.
- `--cmd` runs real `docker exec` with root privileges inside the container.
  The read-only gate is a posture, not a sandbox — with `-allow-write` you are
  one command from data loss, so only the human passes it.
- Your access is scoped to the container named in the curl you were given.
  Locating other containers (listing, ID guessing, URL swapping) is out of
  scope — ask your human partner for the relevant service's curl instead.
- `./curls/*.curl` are live credentials: never `cat`, echo, log, or paste
  their contents. Open a shell with `doksh <service>`, nothing more.
- `doksh ui` holds the live session cookie: loopback only, per-run token,
  same origin enforced. Leave it to the human.
