# Taog

> **GOAT spelled backwards** — Unified self-hosted storage intelligence, full-text/OCR search, deduplication, and bit-rot self-healing.

Taog is a self-hosted, open-source platform written in **Go** (with embedded **SQLite WAL + FTS5**) and **Next.js 15 + Tailwind CSS v4**, packaged as a lightweight Docker Compose stack. It is built to unify and replace fragmented storage tooling such as `sist2`, `Diskover`, `Czkawka`, `rmlint`, and `Spacedrive`.

## Core Capabilities

1. **Unified Multi-Host & NAS Incremental Indexing** — Tracks `(device_id, inode, size, mtime)` with CIFS/SMB remount `st_dev` shift resilience, configurable directory excludes (`TAOG_EXCLUDE_DIRS`), built-in 5-field cron scheduling, and per-mount I/O concurrency throttling.
2. **Weighted Full-Text, OCR, Subtitle & Archive Search** — SQLite FTS5 indexing weighted `bm25(20, 10, 1)` across filenames, paths, source/config text, Tesseract OCR, embedded subtitles, and archive listings with compact snippets, metadata filters (`source_id`, `scope`, `ext`, `mime`, `min_size`, `max_size`), and an inspect drawer.
3. **WebP Thumbnails & 4-Frame Video Filmstrips** — Compact WebP previews and interactive 4-quadrant hover-scrubbing `*_filmstrip.webp` sprite sheets generated during scan passes.
4. **Hardlink-Aware 3-Stage BLAKE3 Exact Deduplication** — Size → 4 KB edge hash → full streaming BLAKE3 hash with `(device_id, inode)` awareness so existing hardlinks report `0 B wasted`.
5. **Merkle-Tree Whole-Folder Duplicate Detection** — Rolls file hashes up the directory tree so cloned folders collapse into single duplicate-tree matches.
6. **Perceptual Media Deduplication** — 64-bit `dHash`/`pHash` image similarity, `ffmpeg` keyframe video matching, and bounded audio signature clustering.
7. **Bit-Rot Detection & 1-Click Self-Healing** — Detects silent checksum drift when `size` and `mtime` remain unchanged and restores corrupted files from verified duplicate copies.
8. **File Health & Magic-Byte Inspector** — Identifies broken media/archives and mismatched extensions via 512-byte magic-byte MIME sniffing with paginated issue browsing.
9. **Semantic Treemaps, Pareto Charts, File Types & Data Tiering** — Covering-index analytics with instant 4-level local zoom, `Age Tier` / `Avg Size` treemap coloring, direct-file inspection, log-scale size-Pareto dual bars, category donut + top-20 extensions (deterministic `.ts` MPEG-TS vs. TypeScript classification), `24h`/`7d`/`30d` growth diffs, and SQL `Hot`/`Warm`/`Cold`/`Frozen` tiering.
10. **Async Jobs, Source CRUD, Protected Paths, Auth & MCP** — Cancelable background jobs (`GET /api/v1/jobs`, `?async=true`), full source CRUD (`POST`/`PATCH`/`DELETE /api/v1/sources`), optional `TAOG_API_KEY` protection for mutations and `/mcp`, reference-only Protected Paths, `#keep-forever` virtual tags, 6-mode dry-run remediation, live SSE updates, and a full JSON-RPC 2.0 MCP server.

## Architecture

- **Backend (`./backend`)**: Pure-Go (`CGO_ENABLED=0`) HTTP/SSE/MCP server using `modernc.org/sqlite` (WAL + FTS5, single writer + 16-connection read-only reader pool, extracted text split into `file_texts` with scoped FTS5 triggers) and `lukechampine.com/blake3`. For legacy pre-split catalogs storing `files.extracted_text` inline, run `taog -migrate-texts` offline to compact into `file_texts` via shadow copy and atomic swap.
- **Frontend (`./frontend`)**: Next.js 15 App Router + React 19 + pure Tailwind CSS v4 6-tab studio UI (`Search`, `Treemap`, `Duplicates`, `Media`, `Integrity`, `Sources`).
- **Website (`./website`)**: Static landing and documentation site for https://www.taog.dev, deployed via GitHub Pages (`.github/workflows/deploy-website.yml`).
- **CI (`.github/workflows/ci.yml`)**: Runs `gofmt`, `go vet`, `go test`, and `go build` on `backend/`, plus `typecheck`, `build`, and palette verification on `frontend/` and `website/`.
- **Default Ports**: Backend API & MCP on `:8115`, Web UI on `:8116`.
- **Homelab Domain**: `https://taog.tunin.io` — live via SWAG reverse proxy on `docker-vm` (`192.168.88.102:8115` backend / `:8116` frontend).

## Key Environment Variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `TAOG_ADDR` | `:8115` | Listen address for REST, SSE, and MCP |
| `TAOG_DB_PATH` | `./data/taog.db` | SQLite WAL database path (keep on local disk) |
| `TAOG_THUMB_DIR` | `./data/thumbs` | WebP thumbnail & video filmstrip cache directory |
| `TAOG_QUARANTINE_DIR` | `./data/quarantine` | Quarantine destination for `quarantine` remediation mode |
| `TAOG_MOUNT_ROOT` | `/mnt` | Base path where host/NAS shares are bind-mounted |
| `TAOG_SCAN_CONCURRENCY` | `4` | Global scan worker pool size |
| `TAOG_EXCLUDE_DIRS` | built-in list | Comma-separated directory exclude patterns (use `none` to disable) |
| `TAOG_CORS_ORIGIN` | `*` | Allowed CORS origin header |
| `TAOG_WEBHOOK_URL` | _(empty)_ | Optional webhook / ntfy endpoint for scan and bit-rot alerts |
| `TAOG_API_KEY` | _(empty)_ | Optional Bearer / `X-API-Key` token required for mutations and `POST /mcp` (`GET /api/v1/health` stays open) |

## Quickstart (Docker Compose)

```bash
docker compose up -d --build
```

- **Web UI:** `http://localhost:8116`
- **API Health:** `http://localhost:8115/api/v1/health`
- **MCP Endpoint:** `POST http://localhost:8115/mcp`

Uncomment and adjust host/NAS bind mounts in `docker-compose.yml` (for example `/mnt:/mnt:ro,rslave`) before scanning production storage.

## Local Development

### Backend (Go 1.26+)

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

## API Highlights

- **Sources & Jobs:** `GET/POST /api/v1/sources`, `PATCH/DELETE /api/v1/sources/{id}`, `POST/DELETE /api/v1/sources/{id}/scan`, `GET /api/v1/jobs`, `DELETE /api/v1/jobs/{id}`
- **Search & Files:** `GET /api/v1/search?q=&scope=&source_id=&ext=&mime=&min_size=&max_size=&limit=&offset=`, `GET /api/v1/files/{id}`, `GET /api/v1/thumbs/{shard}/{file}`
- **Analytics:** `GET /api/v1/analytics/{treemap,size-distribution,file-types,dir-files,growth,tiers}`, `POST /api/v1/analytics/snapshots`
- **Dedup & Media:** `GET /api/v1/dedup/{exact,folders}`, `GET /api/v1/media/similar`, plus `POST .../run?async=true` (all support `limit`/`offset` pagination on high-cardinality lists)
- **Integrity & Remediation:** `GET /api/v1/integrity/{bitrot,issues}`, `POST /api/v1/integrity/{scrub,inspect}`, `POST /api/v1/integrity/bitrot/{id}/heal`, `/api/v1/protected-paths`, `/api/v1/tags`, `POST /api/v1/remediate`
- **Streaming & Agents:** `GET /api/v1/events` (SSE), `POST /mcp` (JSON-RPC 2.0 `initialize`, `tools/list`, `tools/call`)

## License

[MIT](LICENSE)
