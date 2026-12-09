# doksh --cmd + read-only gate Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Mode non-interaktif `--cmd` dengan gate read-only ala portsh: perintah dicek allowlist observasi sebelum dikirim, output mentah pty di-passthrough, exit status di-parse dari pesan tutup server.

**Architecture:** Copy `portsh/readonly.go` + `shellWords` (semua error prefix "read-only mode:" sudah generik) dari `~/personal/portsh`, wire ke flag `--cmd`/`-allow-write` baru di doksh. `runCommand`: tanpa TTY — dial, kirim `cmd\nexit\n` sebagai BinaryMessage, salin semua output ke stdout sambil mengumpulkan buffer, parse `Container closed with code: N` sebagai exit status. Interactive path tidak berubah. Skill `skills/doksh/SKILL.md` dibarukan mengikuti pola `skills/doklog/SKILL.md`.

**Tech Stack:** Go 1.25, gorilla/websocket, x/term (tidak berubah).

**Spec:** docs/superpowers/specs/2026-12-09-doksh-design.md (bagian "langkah kedua")

## Global Constraints

- Output raw passthrough — tanpa marker, tanpa pembersihan prompt/echo (keputusan user: "implement readonly" setelah opsi raw dibahas; bersih menyusul bila CI butuh).
- Gate default-deny: `readOnlyError(cmd)` dibangun portsh — dipakai apa adanya, error tetap prefixed `read-only mode:`.
- Penolakan gate = exit 3 (portsh main.go:91-92 parity).
- Tanpa tty di mode --cmd: tidak MakeRaw, tanpa SIGWINCH, cols/rows URL dibiarkan.
- Komponen interaktif tidak disentuh (exec.go attach loop hanya diubah sedikit bila perlu mengulang pemakaian `ww`).
- Sesi curl tetap sama: satu curl, satu container; skill harus menegaskan aturan itu.

## Review Focus

1. `ls | rm` — tiap segmen pipe dicek allowlist; `rm` tidak ada → ditolak. Test di Task 1.
2. `sed -i`, `find -delete`, `sort -o`, `awk system()` — semua harus kena per-arg limits. Test di Task 1.
3. Gate melewati `2>/dev/null` dan `2>&1` tapi menolak redirect lain (`> file`, `<`, `$( )`, backtick, `; && ||`). Test di Task 1.
4. `--cmd` mem-parse exit code non-nol: server kirim `Container closed with code: 3\n` → doksh exit 3. Test di Task 2 (fakeWS).
5. `--cmd` tanpa gate (-allow-write) tetap jalan untuk perintah apa pun (mis. `touch /tmp/x`), dan exit codenya benar. Test di Task 2.

---

### Task 1: readonly.go + shellWords — port gate dari portsh

**Files:**
- Create: `readonly.go` (portsh verbatim + `shellWords`/`hexValue` dari portsh/curl.go), `readonly_test.go`
- Test: `readonly_test.go` (portsh verbatim + shellWords tests dari portsh/curl_test.go)

**Interfaces:**
- Produces: `readOnlyError(cmd string) error`, `shellWords(input string) ([]string, error)`, `hexValue(runes []rune, i int) (int, bool)` — signature identik portsh.

- [ ] **Step 1: copy tests dulu** — `cp ~/personal/portsh/readonly_test.go readonly_test.go`; potong shellWords tests dari `~/personal/portsh/curl_test.go` ke readonly_test.go. RED: `go test .` → compile error (undefined readOnlyError/shellWords).

- [ ] **Step 2: GREEN** — `cp ~/personal/portsh/readonly.go readonly.go`; tambahkan `shellWords` + `hexValue` (dan import `unicode`) di readonly.go. `go test .` pass.

- [ ] **Step 3: Commit** — `git add -A && git commit -m "feat: read-only allowlist gate (port from portsh)"`

### Task 2: runCommand — raw passthrough + exit code

**Files:**
- Create: `cmd.go`, `cmd_test.go`
- Modify: `exec.go` (ekspor pemanfaatan wsWriter bila perlu; `buildResizeMessage`, `isSessionEnd` tetap)

**Interfaces:**
- Consumes: `dial()` (client.go), `ww.writeFrame`, `isSessionEnd` (exec.go).
- Produces: `sendCommand(ww *wsWriter, cmd string) error` — tulis `cmd+"\nexit\n"`; `runCommand(ctx, req, params, cmd string) (int, error)` — dial, kirim, pompa output ke stdout sambil buffer, parse exit; `parseExitCode(out string) int` — `-1` bila tidak ada.

- [ ] **Step 1: test RED** — TestParseExitCode (menemukan N terakhir dari "Container closed with code: 3", tanpa → -1); TestRunCommandExitCode (fakeWS server: baca pesan pertama → pastikan berisi `cmd\nexit\n` → balas "echo ok\nContainer closed with code: 3\n" → close; runCommand → (3, nil), stdout berisi "echo ok"); TestRunCommandClean (code 0). RED: compile error.

- [ ] **Step 2: GREEN** — implement cmd.go. Parsing exit: regex `Container closed with code: (\d+)`, ambil match TERAKHIR. Tanpa match → runCommand returns error "no exit code observed".

- [ ] **Step 3: run test pass** — `go test .`

- [ ] **Step 4: Commit** — `git add -A && git commit -m "feat: raw passthrough command runner with exit-code parse"`

### Task 3: wiring CLI — --cmd, -allow-write, exit 3

**Files:**
- Modify: `main.go` (flag, reorder list, usage, dispatch, exit codes), `main_test.go` (reorder cases baru)

**Interfaces:**
- Consumes: `readOnlyError`, `runCommand` (Tasks 1-2).

- [ ] **Step 1: test RED** — TestReorderArgs case `{"api","--cmd","ls -la"}` → flags di depan; TestGuardReadOnly (`guard{cmd:"rm -rf /"}` → error; dengan allow-write → nil; cmd kosong → error). RED: undefined guard/flag tidak ada.

- [ ] **Step 2: GREEN** — main.go: flag `--cmd` (string) + `-allow-write` (bool); reorder `isDokshFlag`/`isBoolFlag` tambah `cmd` / (cmd bukan bool); usage blok baru; dispatch: bila cmd → guard (allow-write skip) → error ke stderr + exit 3 → else `runCommand` → exit dengan code tersebut (errornya exit 1 kecuali run error = 1).

- [ ] **Step 3: smoke** — build; `./doksh api --cmd "rm -rf /"` tanpa store → gate belum sempat dicek? Gate dicek SEBELUM resolve curl? portsh mengecek guard setelah parse curl (line 91 setelah resolve). Urutan: resolve curl dulu (perlu curl valid), baru guard, baru run. Smoke: curl dummy via stdin dengan --cmd gate → exit 3; --cmd "touch /tmp/doksh-t" -allow-write → exit dengan code touch (0/1 tergantung write permission; tanpa server nyata: dial gagal → exit 1 + pesan — cukup).

- [ ] **Step 4: run test pass** — `go test .`

- [ ] **Step 5: Commit** — `git add -A && git commit -m "feat: --cmd with read-only gate and exit-3 posture"`

### Task 4: skill doksh + README

**Files:**
- Create: `skills/doksh/SKILL.md`
- Modify: `README.md` (bagian `--cmd`: raw output, gate, `-allow-write`, exit codes)

**Interfaces:**
- Produces: skill terpasang-patut: `cp -r skills/doksh ~/.config/opencode/skills/` (instruksi di dalam file, mirroring doklog).

- [ ] **Step 1: SKILL.md** — mirror doklog/SKILL.md: frontmatter `name: doksh` + description (trigger: exec/terminal/shell kedalam container via Dokploy, gate read-only, --cmd, close 4000/4003, HTTP 401/403); hard rule satu curl satu container; cara copy curl terminal; bagian interactive & --cmd; tabel perilaku gate (allowlist ringkas + per-arg bans + `-allow-write`); catatan: output --cmd mentah (echo+prompt), exit code dari pesan close; jangan commit curl.

- [ ] **Step 2: README** — bagian non-interactive: contoh `doksh api --cmd "ls -la /app"`, `-allow-write`, raw output disclaimer, exit 3 posture.

- [ ] **Step 3: gate penuh** — `go vet ./... && go test -race ./...`

- [ ] **Step 4: Commit** — `git add -A && git commit -m "docs: doksh skill and --cmd readme"`
