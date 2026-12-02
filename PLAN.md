# Taog — Unified Storage Intelligence, Search, Deduplication & Self-Healing Engine

> **Project Identity:** **Taog** (`github.com/jerrytunin/taog` · Forgejo `https://forgejo.tunin.io/jerrytunin/taog` · `ssh://git@forgejo.tunin.io:2222/jerrytunin/taog.git`)
> **Ports:** Backend API/SSE/MCP `:8115` · Next.js Studio UI `:8116`
> **Homelab Domain:** `https://taog.tunin.io` — live over TLS-trusted SWAG reverse proxy on `docker-vm` (`192.168.88.102:8115` / `:8116`); ports `8115` & `8116` are configured on `docker-vm`.
> **Public website** source for https://www.taog.dev lives in `./website`, including the landing page and documentation. GitHub Actions builds the static export for Pages. The export includes Apache rules for WHM hosting.

## 1. Overview
A from-scratch, open-source, self-hosted platform built in **Go** (native high-concurrency scanner, indexer, deduplicator, and integrity healer) and **Next.js + Tailwind CSS v4** (modern unified web UI). It combines and surpasses `sist2` + `Diskover Enterprise` + `Czkawka` + `rmlint` + `Spacedrive` into a single Docker Compose stack:

1. **Multi-Host & NAS Incremental Indexing:** Tracks `(device_id, inode, size, mtime)` with per-mount I/O concurrency throttling across Unraid shares and remote Linux/Windows VMs.
2. **Full-Text Search + OCR + Video Subtitles + Archive Inspection:** Embedded **SQLite FTS5** search engine indexing filenames, paths, EXIF/media tags, source/config text, `tesseract` OCR on images/scanned PDFs, embedded `.srt`/`.ass` video subtitles, and archive contents (`.zip`/`.tar.gz`/`.7z`).
3. **Hardlink-Aware 3-Stage `BLAKE3` Exact Deduplication:**
   - Groups by `size > 0` (`0` disk reads for unique sizes) → `4 KB` edge `BLAKE3` hash (first/last `2 KB`) → full streaming `BLAKE3` hash.
   - Tracks `(device_id, inode)` so already-hardlinked files (e.g., Unraid torrent/media hardlinks) are marked **`0 Bytes Wasted (Already Hardlinked)`** and never falsely counted or deleted.
4. **Merkle-Tree Whole-Folder Duplicate Detection:** Rolls up file hashes to parent directories so 100% cloned folders (or 95%+ subset folders) collapse into a single **Duplicate Directory Tree** match instead of flooding the UI with thousands of individual file rows.
5. **Perceptual Media Deduplication + Hoverable Previews:**
   - 64-bit `dHash`/`pHash` perceptual image hashing (`Hamming distance <= 8`), `ffmpeg` keyframe perceptual video hashing, and audio duration/tag/fingerprint matching.
   - Generates compact WebP thumbnails and 4-frame hoverable video filmstrip previews during scanning.
6. **Interactive Storage Treemaps + Historical Growth Delta + Data Tiering:**
   - Sunburst/treemap drill-down explorer across all hosts and shares.
   - **24h / 7d / 30d Storage Growth Diff** snapshots showing the exact folders and files that grew or shrank.
   - **Hot / Warm / Cold / Frozen Data Tiering** by modification/access age (`<30d`, `1–6m`, `6m–2y`, `>2y`).
7. **Bit-Rot Detection & 1-Click Self-Healing from Duplicates:**
   - Detects silent data corruption when a file's `BLAKE3` hash changes while `size` and `mtime` remain unchanged.
   - **Self-Heals** corrupted files in 1 click by restoring from any verified healthy duplicate copy across your NAS or VMs.
8. **File Health & Magic-Byte Inspector:**
   - Detects **Broken / Corrupted Files** (truncated JPEGs/PNGs, unplayable video/audio streams, broken PDFs/archives).
   - Detects **Mismatched Extensions** via 512-byte magic-byte MIME sniffing with a 1-click **Fix Extension** action.
9. **Protected Paths, Virtual Tags & Safe 4-Mode Remediation Studio:**
   - Supports **Protected Paths** (reference-only directories that can never be deleted), virtual tags (`#keep-forever`, `#archive`), smart auto-selection rules (*Keep Newest/Oldest/Highest Resolution/Path Priority*), and **Quarantine, Hardlink/Reflink, Symlink, or Delete** actions.
10. **Built-in MCP & REST API + Webhook/Ntfy Alerts:** Native API and MCP tool definitions so homelab AI agents (**Hermes**, **GrokBot**, **Antigravity**) can query files, growth deltas, and reclaimable space.

---

## 2. Project Type
- **Project Type:** **WEB + BACKEND (Full-Stack Self-Hosted Application)**
- **Primary Agents:** `project-planner` → `database-architect` → `backend-specialist` → `frontend-specialist` → `devops-engineer`

---

## 3. Success Criteria
- [x] **Sub-second Search:** Full-text, OCR, subtitle, and metadata queries return in `< 100ms` via SQLite WAL + FTS5.
- [x] **Hardlink & Merkle Folder Dedup:** Accurately separates true wasted-space duplicates from same-inode hardlinks and rolls up cloned folders into whole-directory duplicate matches.
- [x] **Bit-Rot Self-Healing:** Detects simulated silent byte corruption (`mtime`/`size` preserved, bytes altered) and restores the corrupted file from a healthy duplicate copy.
- [x] **File Health & Perceptual Media:** Flags corrupted media/archives, mismatched file extensions, and resized/re-encoded image/video duplicates with WebP thumbnail/filmstrip previews.
- [x] **Historical Growth Diff & Tiering:** Computes directory size diffs between scan snapshots and classifies storage into Hot/Warm/Cold/Frozen tiers.
- [x] **GitHub Live + Forgejo Remote Configured:** Repository live at `github.com/jerrytunin/taog`; secondary remote `forgejo` = `ssh://git@forgejo.tunin.io:2222/jerrytunin/taog.git`.

---

## 4. File Structure

```text
taog/
├── README.md
├── PLAN.md
├── LICENSE                        # MIT License
├── docker-compose.yml             # Production & Homelab stack (Go engine :8115 + Next.js UI :8116)
├── .gitignore
├── backend/
│   ├── Dockerfile                 # Includes ffmpeg, tesseract-ocr, poppler-utils
│   ├── go.mod
│   ├── go.sum
│   ├── cmd/
│   │   └── server/
│   │       └── main.go            # HTTP/SSE server, cron scheduler, MCP endpoint
│   └── internal/
│       ├── config/                # Env, mount sources, protected paths
│       ├── db/                    # SQLite WAL schema, FTS5, snapshots, tags, bitrot log
│       ├── scanner/               # Incremental walker, magic-byte sniffer, OCR/subtitle/text extractor, thumbnails
│       ├── dedup/                 # 3-stage BLAKE3 exact engine, hardlink filter, Merkle folder rollup, pHash media
│       ├── health/                # Bit-rot scrubber + self-healer, broken file & bad-extension inspector
│       ├── analytics/             # Treemap rollups, 24h/7d/30d snapshot diffs, Hot/Warm/Cold tiering
│       ├── remediate/             # Protected-path guard, Quarantine, Hardlink, Symlink, Delete, Fix-Ext
│       └── api/                   # REST handlers, SSE progress broadcaster, MCP JSON-RPC handler
├── website/  # Public landing page and docs
└── frontend/
    ├── Dockerfile
    ├── package.json
    ├── tsconfig.json
    ├── next.config.ts
    └── src/
        ├── app/
        │   ├── layout.tsx
        │   ├── page.tsx           # Unified Command Center: Search + Growth Delta + Quick Stats
        │   ├── treemap/           # Interactive Treemap + 24h/7d/30d Growth Diff + Cold Data Tiers
        │   ├── duplicates/        # Exact Files, Whole-Folder Clones & Hardlink Inspector
        │   ├── media/             # Perceptual Image/Video/Audio Similarity + Filmstrip Previews
        │   ├── integrity/         # Bit-Rot Self-Healer, Broken Files & Bad Extension Fixer
        │   └── sources/           # Mount Sources, Protected Paths, Tags & Cron Schedules
        ├── components/
        └── lib/
            └── api.ts
```

---

## 5. Task Breakdown & Dependency Graph

| Task ID | Name | Agent | Skills | Priority | Dependencies | Status | INPUT → OUTPUT → VERIFY |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **T1** | **GitHub + Forgejo Repository Bootstrap** | `devops-engineer` | `gitea-workflow`, `bash-linux` | **P0** | None | **Done (GitHub live, Forgejo remote configured)** | **IN:** Final project name (`taog`) & GitHub owner (`jerrytunin`) → **OUT:** GitHub repo + Forgejo remote (`ssh://git@forgejo.tunin.io:2222/jerrytunin/taog.git`) → **VERIFY:** `git remote -v` & initial commit pushed |
| **T2** | **SQLite WAL + FTS5 + Snapshot & Integrity Schema** | `database-architect` | `database-design`, `clean-code` | **P0** | T1 | **Done (Core)** | **IN:** Schema for `sources`, `files`, `files_fts`, `dir_merkle`, `snapshots`, `tags`, `protected_paths`, `bitrot_events` → **OUT:** `backend/internal/db/` + REST/SSE/MCP base → **VERIFY:** `go test ./internal/db/... ./internal/api/...` passes |
| **T3** | **Incremental Walker, Magic-Byte Sniffer, OCR/Subtitle Extractor & Filmstrip Generator** | `backend-specialist` | `clean-code`, `performance-profiling` | **P1** | T2 | **Done** | **IN:** Mount roots → **OUT:** `backend/internal/scanner/` → **VERIFY:** `go test ./internal/scanner/...` passes |
| **T4** | **Hardlink-Aware 3-Stage `BLAKE3` Dedup + Merkle Whole-Folder Clones** | `backend-specialist` | `clean-code`, `performance-profiling` | **P1** | T2 | **Done** | **IN:** Indexed files → **OUT:** `backend/internal/dedup/exact.go` & `folders.go` → **VERIFY:** Unit tests verify hardlinks = 0B wasted & cloned folders group together |
| **T5** | **Perceptual Media Similarity (`pHash`/`dHash` + Video Keyframes + Audio)** | `backend-specialist` | `clean-code` | **P1** | T2 | **Done** | **IN:** Media files → **OUT:** `backend/internal/dedup/perceptual.go` → **VERIFY:** `go test ./internal/dedup/...` passes |
| **T6** | **Bit-Rot Scrubber & Self-Healer + Broken File / Bad Extension Inspector** | `backend-specialist` | `clean-code` | **P1** | T3, T4 | **Done** | **IN:** Checksummed files → **OUT:** `backend/internal/health/` → **VERIFY:** `go test ./internal/health/...` verifies bit-rot detection & self-healing |
| **T7** | **Storage Treemaps, 24h/7d/30d Growth Delta & Hot/Warm/Cold Tiering** | `backend-specialist` | `clean-code` | **P1** | T2, T3 | **Done** | **IN:** Directory sizes & snapshots → **OUT:** `backend/internal/analytics/` → **VERIFY:** `go test ./internal/analytics/...` verifies snapshot delta diffs & age brackets |
| **T8** | **Safe Remediation Studio, Protected Paths, REST/SSE & MCP Endpoint** | `backend-specialist` | `api-patterns`, `clean-code` | **P1** | T4, T5, T6, T7 | Done | Six-mode engine in `backend/internal/remediate/`, protected paths and virtual tags, REST execution and SSE reports, and five MCP query tools. |
| **T9** | **Next.js Unified Web UI (6-Tab Studio)** | `frontend-specialist` | `frontend-design`, `nextjs-react-expert`, `tailwind-patterns` | **P2** | T8 | Done | Search includes inline tags and an SSE feed. Treemap covers growth and storage tiers. Duplicates shows Merkle folder clones and hardlinks with a guarded remediation dialog. Media compares perceptual matches with WebP thumbnails and filmstrips. Integrity supports bit-rot scrubs, one-click healing and extension fixes from magic bytes. Sources manages scan triggers, SSE progress, protected paths and virtual tags. |
| **T10** | **Docker Compose Deployment, SWAG SSL & Live Homelab Verification** | `devops-engineer` | `homelab-provisioner`, `verify-changes` | **P3** | T9 | Done | Deployed on `docker-vm` (`192.168.88.102:8115` / `:8116`) behind TLS-trusted SWAG (`https://taog.tunin.io`); live E2E verification passed across search, hardlink/Merkle dedup, perceptual media + WebP thumbs, health/extension remediation, bit-rot detection & self-healing, growth diff, tiering, SSE, and MCP; local, Forgejo, GitHub, and `docker-vm` synced. |
