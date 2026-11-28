# Taog

> **GOAT spelled backwards** — Unified self-hosted storage intelligence, full-text/OCR search, deduplication, and bit-rot self-healing.

Taog is a self-hosted, open-source platform written in **Go** (with embedded **SQLite WAL + FTS5**) and **Next.js 15 + Tailwind CSS v4**, packaged as a lightweight Docker Compose stack. It is built to unify and replace fragmented storage tooling such as `sist2`, `Diskover`, `Czkawka`, `rmlint`, and `Spacedrive`.

## Core Capabilities

1. **Unified Multi-Host & NAS Incremental Indexing** — Tracks `(device_id, inode, size, mtime)` with per-mount I/O concurrency throttling across NAS shares and mounted VMs.
2. **Instant Full-Text, OCR, Subtitle & Archive Search** — SQLite FTS5 indexing across filenames, paths, source/config text, EXIF/media metadata, Tesseract OCR, embedded video subtitles, and archive listings.
3. **WebP Thumbnails & Video Hover Filmstrips** — Compact WebP previews and 4-frame video sprite sheets generated during scan passes.
4. **Hardlink-Aware 3-Stage BLAKE3 Exact Deduplication** — Size → 4 KB edge hash → full streaming BLAKE3 hash with `(device_id, inode)` awareness so existing hardlinks report `0 B wasted`.
5. **Merkle-Tree Whole-Folder Duplicate Detection** — Rolls file hashes up the directory tree so cloned folders collapse into single duplicate-tree matches.
6. **Perceptual Media Deduplication** — 64-bit `dHash`/`pHash` image similarity and `ffmpeg` keyframe video matching.
7. **Bit-Rot Detection & 1-Click Self-Healing** — Detects silent checksum drift when `size` and `mtime` remain unchanged and restores corrupted files from verified duplicate copies.
8. **File Health & Magic-Byte Inspector** — Identifies broken media/archives and mismatched extensions via 512-byte magic-byte MIME sniffing.
9. **Interactive Treemaps, Growth Deltas & Data Tiering** — Storage breakdown treemaps, `24h` / `7d` / `30d` folder growth diffs, and `Hot` / `Warm` / `Cold` / `Frozen` age tiers.
10. **Protected Paths, Safe Remediation & MCP API** — Reference-only Protected Paths, virtual tags, Quarantine/Hardlink/Symlink/Delete actions, live SSE updates, and a built-in JSON-RPC MCP endpoint.

## Architecture

- **Backend (`./backend`)**: Pure-Go (`CGO_ENABLED=0`) HTTP/SSE/MCP server using `modernc.org/sqlite` (WAL + FTS5) and `lukechampine.com/blake3`.
- **Frontend (`./frontend`)**: Next.js 15 App Router + React 19 + pure Tailwind CSS v4 6-tab studio UI (`Search`, `Treemap`, `Duplicates`, `Media`, `Integrity`, `Sources`).
- **Default Ports**: Backend API & MCP on `:8115`, Web UI on `:8116`.
- **Homelab Domain**: `https://taog.tunin.io` — SWAG reverse proxy (`taog.subdomain.conf`) is configured; ports `8115` & `8116` are reserved in `PORTS.md` for T10 deployment.
- **Public website** source for https://www.taog.dev lives in `./website`, including the landing page and documentation. GitHub Actions builds the static export for Pages. The export includes Apache rules for WHM hosting.

## Quickstart (Docker Compose)

```bash
docker compose up -d --build
```

- **Web UI:** `http://localhost:8116`
- **API Health:** `http://localhost:8115/api/v1/health`
- **MCP Endpoint:** `POST http://localhost:8115/mcp`

Uncomment and adjust host/NAS bind mounts in `docker-compose.yml` (for example `/mnt:/mnt:ro,rslave`) before scanning production storage.

## Local Development

### Backend (Go 1.25+)

```bash
cd backend
CGO_ENABLED=0 go test -v ./...
CGO_ENABLED=0 go run ./cmd/server
```

### Frontend (Node.js 24+)

```bash
cd frontend
npm install
npm run typecheck
npm run dev
```

## Roadmap

- [x] **T1:** Repository bootstrap — GitHub live, Forgejo remote configured (`https://forgejo.tunin.io/jerrytunin/taog`)
- [x] **T2:** SQLite WAL + FTS5 + snapshot & integrity schema + API/MCP skeleton
- [x] **T3:** Incremental walker, magic-byte sniffer, OCR/subtitle extractor & filmstrips
- [x] **T4:** Hardlink-aware 3-stage BLAKE3 exact dedup + Merkle folder clones
- [x] **T5:** Perceptual media similarity (`pHash`/`dHash` + video keyframes)
- [x] **T6:** Bit-rot scrubber & 1-click self-healer + broken file inspector
- [x] **T7:** Storage treemaps, 24h/7d/30d growth delta & Hot/Warm/Cold tiering
- [x] **T8:** Safe remediation studio, protected paths & full MCP tools
- [ ] **T9:** Full live wiring across all 6 Next.js studio tabs
- [ ] **T10:** Homelab Docker Compose deployment on `docker-vm` & SWAG SSL

## License

[MIT](LICENSE)
