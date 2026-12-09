# doksh — terminal interaktif container di belakang Dokploy

Tanggal: 2026-12-09 · Status: menunggu persetujuan

## Intent & why

CLI untuk membuka shell interaktif di container yang dikelola Dokploy, lewat endpoint
WebSocket `/docker-container-terminal`. Adik kembar dari `portlog`/`portsh` (Portainer)
dan `doklog` (log Dokploy): input satu perintah curl yang di-copy dari DevTools browser.

Curl yang dipaste sudah lengkap (URL `wss` + cookie `better-auth` + Origin) — bukan dua
langkah seperti portsh (POST exec → WebSocket). Protokol (terverifikasi dari source
Dokploy canary):

- frame client `client → server` text = keystroke → pty stdin
- frame `client → server` JSON `{"type":"resize","cols":N,"rows":N}` = resize (SIGWINCH)
- frame `server → client` = output pty mentah; saat exit server mengirim
  `\nContainer closed with code: N\n` lalu menutup socket
- query `cols`/`rows` di URL menentukan ukuran pty awal (1..1000, default 80x24)
- `serviceId` di URL dipakai server untuk cek kepemilikan container — harus dipertahankan

## Goals

- Paste curl terminal (argumen / stdin / `--curl-file` / store `curls/<service>.curl`)
  → shell interaktif, raw mode `/dev/tty`, mirroring dua arah.
- Ukuran pty awal = ukuran TTY lokal (ioctl), bukan `cols=93&rows=17` dari curl.
- SIGWINCH → kirim frame resize.
- Exit: socket tertutup / server mengirim "Container closed" → exit dengan status aman (0).
- Store dan `ui` seperti doklog: `doksh --list`, `doksh <service>`, `doksh ui`.
- Reuse file dari `doklog`: `curl.go`, `client.go` (handshake/headers), `store.go`, `ui.go`.

## Non-goals (v1)

- Tanpa mode non-interaktif `--cmd` (langkah kedua, menyusul — output pty butuh trik
  marker dan pembersihan heuristik).
- Tanpa gate read-only ala portsh untuk v1 (hanya relevan pada `--cmd`).
- Tanpa log container (punya `doklog`), tanpa refresh sesi bila cookie kedaluwarsa
  (paste curl baru, sama seperti doklog).
- Tanpa dukungan khusus jalur `serverId` SSH — passthrough saja kalau ada di URL.

## Anti-goals

- Tidak pernah membuang `serviceId` dari URL (ikatan kepemilikan terminal).
- Curl berisi cookie sesi penuh: tidak pernah dicommit; `.gitignore` dari hari pertama
  mengikuti pola portsh/doklog (`curls/`, `*.curl`).

## Constraints

- Go, struktur file meniru doklog; Linux/`/dev/tty`.
- Pasted curl harus membawa cookie `better-auth.session_token`.
- Origin + header dari curl juga disertakan dalam handshake.

## Approaches

1. **Fork pola doklog + bagian TTY dari portsh** (dipilih): kode parsing curl, store,
   ui sudah terbukti; tambahan baru hanya exec loop dan frame resize. Diff paling kecil,
   UX konsisten dengan portlog/doklog/portsh.
2. Pakai `websocat` + script wrapper — ditolak: dependensi eksternal, UX tidak konsisten,
   resize/exit handling rapuh.
3. Sertakan `--cmd` dari awal — ditolak: parsing output pty bersifat heuristik dan
   memperbesar diff sebelum jalur interaktif terbukti.

## Keputusan (kualan saya, boleh dikoreksi)

- v1 interaktif saja: `doksh '<curl>'`, `doksh <service>`, stdin pipa curl, `doksh ui`,
  `doksh --list`. Tanpa flag tambahan selain punya doklog.
- `activeWay` dipertahankan dari URL; tidak ada flag override shell di v1.
- `cols`/`rows` curl ditimpa ukuran TTY lokal — tidak ada flag override di v1.
- Nama biner: `doksh`.

## Untuk builder

- Handshake ulang parse curl terminal; perbarui query `cols`/`rows` dari ioctl.
- Loop exec: read socket → tty, tty → socket, `ws.CloseHandler`, restore termios saat exit,
  sinyal SIGWINCH/SIGINT/SIGTERM ditangani dengan rapi.
- Tampilkan "Container closed with code: N" dari server apa adanya.
- Tidak mengirim apa pun sebelum server siap.
- Verifikasi manual dengan curl asli pengguna (terminal `internal.tlab.co.id`).
- Langkah kedua (terpisah, setelah v1 jalan): `--cmd` + gate read-only portsh.
