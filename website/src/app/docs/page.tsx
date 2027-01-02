import type { Metadata } from "next";
import Link from "next/link";
import { StatusPill, type Status } from "@/components/Brand";
import { CodeBlock } from "@/components/CodeBlock";
import { SiteFooter } from "@/components/SiteFooter";
import { SiteHeader } from "@/components/SiteHeader";
import { QUICKSTART, REPO_URL, VERSION } from "@/lib/site";

export const metadata: Metadata = {
  title: "Documentation",
  description:
    "Self-host Taog with Docker Compose: ports, environment variables, read-only :ro,rslave NAS mounts, the REST, SSE, and JSON-RPC 2.0 MCP API, and the safety model behind remediation and bit-rot healing.",
  alternates: { canonical: "/docs/" },
};

/* ------------------------------------------------------------------------ */
/* Table of contents                                                         */
/* ------------------------------------------------------------------------ */

const TOC: { group: string; items: [string, string][] }[] = [
  {
    group: "Getting started",
    items: [
      ["requirements", "Requirements"],
      ["quickstart", "Quickstart"],
      ["ports", "Ports"],
      ["compose", "Compose file"],
    ],
  },
  {
    group: "Configuration",
    items: [
      ["environment", "Environment variables"],
      ["mounts", "Read-only mounts"],
      ["sources", "Registering sources"],
    ],
  },
  {
    group: "API reference",
    items: [
      ["conventions", "Conventions"],
      ["rest", "REST"],
      ["sse", "Server-sent events"],
      ["mcp", "MCP · JSON-RPC 2.0"],
    ],
  },
  {
    group: "Safety model",
    items: [
      ["safety", "Layers of protection"],
      ["protected-paths", "Protected Paths"],
      ["virtual-tags", "#keep-forever tags"],
      ["remediation", "Dry-run remediation"],
      ["bitrot", "Bit-rot donor verification"],
    ],
  },
  {
    group: "Operations",
    items: [
      ["reverse-proxy", "Reverse proxy"],
      ["troubleshooting", "Troubleshooting"],
      ["from-source", "Build from source"],
    ],
  },
];

/* ------------------------------------------------------------------------ */
/* Doc primitives                                                            */
/* ------------------------------------------------------------------------ */

function Section({
  id,
  index,
  title,
  status,
  children,
}: {
  id: string;
  index: string;
  title: string;
  status?: Status;
  children: React.ReactNode;
}) {
  return (
    <section id={id} className="mt-14 border-t border-line pt-14 first:mt-0 first:border-t-0 first:pt-0">
      <header className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <span className="font-mono text-[12px] tabular-nums text-signal">{index}</span>
        <h2 className="text-[1.75rem] font-semibold leading-tight tracking-[-0.022em] text-bone">
          {title}
        </h2>
        {status && <StatusPill status={status} />}
      </header>
      <div className="mt-5">{children}</div>
    </section>
  );
}

function H3({ id, children }: { id?: string; children: React.ReactNode }) {
  return (
    <h3 id={id} className="mt-10 text-lg font-semibold tracking-[-0.01em] text-bone">
      {children}
    </h3>
  );
}

function P({ children }: { children: React.ReactNode }) {
  return <p className="mt-4 max-w-3xl text-pretty text-[15px] leading-[1.75] text-ash">{children}</p>;
}

function C({ children }: { children: React.ReactNode }) {
  return (
    <code className="whitespace-nowrap rounded-sm border border-line bg-panel px-1.5 py-px font-mono text-[0.84em] text-bone">
      {children}
    </code>
  );
}

function B({ children }: { children: React.ReactNode }) {
  return <strong className="font-medium text-bone">{children}</strong>;
}

function Table({ head, rows }: { head: string[]; rows: React.ReactNode[][] }) {
  return (
    <div className="mt-6 overflow-x-auto rounded-md border border-line">
      <table className="w-full min-w-[640px] border-collapse text-left text-[13.5px]">
        <thead>
          <tr className="border-b border-line bg-panel">
            {head.map((h) => (
              <th
                key={h}
                scope="col"
                className="px-4 py-2.5 font-mono text-[10.5px] font-normal uppercase tracking-[0.18em] text-ash"
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row, r) => (
            <tr key={r} className="border-b border-line align-top last:border-b-0">
              {row.map((cell, c) => (
                <td key={c} className={`px-4 py-3 leading-relaxed ${c === 0 ? "text-bone" : "text-ash"}`}>
                  {cell}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Callout({
  tone,
  title,
  children,
}: {
  tone: "signal" | "fault" | "verified";
  title: string;
  children: React.ReactNode;
}) {
  const styles = {
    signal: "border-l-signal text-signal",
    fault: "border-l-fault text-fault",
    verified: "border-l-verified text-verified",
  }[tone];
  return (
    <aside className={`mt-6 max-w-3xl rounded-r-md border border-l-2 border-line bg-panel px-5 py-4 ${styles}`}>
      <p className="font-mono text-[11px] uppercase tracking-[0.18em]">{title}</p>
      <div className="mt-2 text-[14.5px] leading-relaxed text-ash">{children}</div>
    </aside>
  );
}

function Endpoint({
  method,
  path,
  status = "live",
  summary,
  children,
}: {
  method: "GET" | "POST" | "PATCH" | "DELETE";
  path: string;
  status?: Status;
  summary: string;
  children: React.ReactNode;
}) {
  return (
    <article className="mt-8 overflow-hidden rounded-md border border-line">
      <header className="flex flex-wrap items-center gap-3 border-b border-line bg-panel px-4 py-3">
        <span
          className={`rounded-sm px-1.5 py-0.5 font-mono text-[10.5px] font-semibold tracking-wider ${
            method === "GET"
              ? "bg-verified/15 text-verified"
              : method === "DELETE"
                ? "bg-fault/15 text-fault"
                : "bg-signal/15 text-signal"
          }`}
        >
          {method}
        </span>
        <code className="font-mono text-[14px] text-bone">{path}</code>
        <StatusPill status={status} className="ml-auto" />
      </header>
      <div className="px-4 pb-5 pt-1">
        <p className="mt-3 text-[14.5px] leading-relaxed text-ash">{summary}</p>
        {children}
      </div>
    </article>
  );
}

function Codes({ items }: { items: [string, string][] }) {
  return (
    <dl className="mt-4 grid gap-x-4 gap-y-1.5 font-mono text-[12px] sm:grid-cols-[4rem_1fr]">
      {items.map(([code, text]) => (
        <div key={code + text} className="contents">
          <dt
            className={
              code.startsWith("2") ? "text-verified" : code.startsWith("4") ? "text-signal" : "text-fault"
            }
          >
            {code}
          </dt>
          <dd className="text-ash">{text}</dd>
        </div>
      ))}
    </dl>
  );
}

/* ------------------------------------------------------------------------ */
/* Snippets                                                                  */
/* ------------------------------------------------------------------------ */

const COMPOSE = `services:
  taog-backend:
    build:
      context: ./backend
      dockerfile: Dockerfile
    container_name: taog-backend
    restart: unless-stopped
    ports:
      - "8115:8115"
    environment:
      - TAOG_ADDR=:8115
      - TAOG_DB_PATH=/data/taog.db
      - TAOG_THUMB_DIR=/data/thumbs
      - TAOG_MOUNT_ROOT=/mnt
      - TAOG_CORS_ORIGIN=*
      - TAOG_SCAN_CONCURRENCY=4
    volumes:
      - ./data:/data
      # Uncomment to expose host/NAS mounts read-only for indexing:
      # - /mnt:/mnt:ro,rslave

  taog-frontend:
    build:
      context: ./frontend
      dockerfile: Dockerfile
      args:
        - NEXT_PUBLIC_API_URL=http://localhost:8115
    container_name: taog-frontend
    restart: unless-stopped
    ports:
      - "8116:3000"
    environment:
      - NEXT_PUBLIC_API_URL=http://localhost:8115
    depends_on:
      - taog-backend`;

const MOUNTS = `    volumes:
      - ./data:/data
      # Unraid user shares
      - /mnt/user:/mnt/user:ro,rslave
      # NFS / SMB shares mounted on the host (fstab, autofs, systemd)
      - /srv/nas:/mnt/nas:ro,rslave
      # A second disk or VM export
      - /mnt/backups:/mnt/backups:ro,rslave`;

const TOOLS_LIST = `{
  "jsonrpc": "2.0",
  "id": 2,
  "result": {
    "tools": [
      {
        "name": "taog_search_files",
        "description": "Search indexed filenames, paths, OCR text, subtitles, and archive contents via SQLite FTS5.",
        "inputSchema": {
          "type": "object",
          "properties": { "query": { "type": "string" } },
          "required": ["query"]
        }
      },
      {
        "name": "taog_storage_growth",
        "description": "Query 24h, 7d, or 30d directory growth deltas across indexed hosts and NAS shares.",
        "inputSchema": {
          "type": "object",
          "properties": { "window": { "type": "string", "enum": ["24h", "7d", "30d"] } }
        }
      },
      {
        "name": "taog_reclaimable_summary",
        "description": "Summarize reclaimable space from exact BLAKE3 duplicates, Merkle folder clones, and perceptual media matches.",
        "inputSchema": { "type": "object", "properties": {} }
      }
    ]
  }
}`;

const NGINX = `# SWAG / nginx: Taog API, live events, and MCP behind one hostname
location /api/ {
    proxy_pass http://taog-backend:8115;
}

location = /api/v1/events {
    proxy_pass http://taog-backend:8115;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_buffering off;          # stream events as they happen
    proxy_cache off;
    proxy_read_timeout 1h;        # keepalives arrive every 25 s
}

location = /mcp {
    proxy_pass http://taog-backend:8115;
}

location / {
    proxy_pass http://taog-frontend:3000;
}`;

const HEAL_STEPS: [string, React.ReactNode][] = [
  [
    "Re-check the target",
    <>
      The event must still be open, the indexed digest must still equal the expected digest, and the
      file&apos;s size and mtime must still match the index. A file that was legitimately edited
      after detection is never overwritten (<C>ErrTargetChanged</C>).
    </>,
  ],
  [
    "Resolve paths defensively",
    <>
      Absolute paths, NUL bytes, <C>..</C> segments, and symlinks that resolve outside the source
      root are refused, and the target must be a regular file (<C>ErrUnsafePath</C>).
    </>,
  ],
  [
    "Retry the target first",
    <>
      If the target now hashes clean — the mismatch was a transient read fault — the event closes
      and nothing is copied.
    </>,
  ],
  [
    "Verify the donor on disk",
    <>
      Each duplicate candidate is re-hashed with BLAKE3 before use. Hardlinks of the target (same
      inode, therefore the same rotten bytes) are rejected, and a donor that fails to read or verify
      is skipped in favor of the next.
    </>,
  ],
  [
    "Stream into a temp file beside the target",
    <>
      Same directory, same filesystem — so the final rename is atomic. The bytes are hashed as they
      are written, and the temp file is verified again.
    </>,
  ],
  [
    "Restore metadata, rename, verify",
    <>
      The temp file receives the target&apos;s mode and mtime, atomically replaces it, and the
      result is hashed one final time before the event is marked healed.
    </>,
  ],
];

/* ------------------------------------------------------------------------ */
/* Page                                                                      */
/* ------------------------------------------------------------------------ */

export default function DocsPage() {
  return (
    <>
      <SiteHeader page="docs" />

      <main id="main">
        {/* Docs masthead */}
        <div className="relative overflow-hidden border-b border-line">
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 bg-grid [mask-image:radial-gradient(ellipse_60%_90%_at_10%_0%,#000_15%,transparent_70%)]"
          />
          <div className="relative mx-auto max-w-7xl px-4 pb-14 pt-14 sm:px-6 lg:px-8 lg:pb-16 lg:pt-20">
            <p className="font-mono text-[11px] uppercase tracking-[0.22em] text-ash">
              <span className="text-signal">§ Docs</span> · v{VERSION}
            </p>
            <h1 className="mt-5 max-w-3xl text-balance text-4xl font-semibold leading-[1.02] tracking-[-0.035em] text-bone sm:text-5xl">
              Self-hosting Taog
            </h1>
            <p className="mt-5 max-w-2xl text-pretty text-[17px] leading-relaxed text-ash">
              Compose quickstart, configuration, read-only NAS mounts, the complete HTTP surface,
              and the safety model behind every action that writes to disk.
            </p>
            <div className="mt-7 flex flex-wrap items-center gap-x-6 gap-y-3 text-[13px] text-ash">
              <span className="flex items-center gap-2">
                <StatusPill status="live" /> all documented endpoints and safeguards are live in v{VERSION}
              </span>
            </div>
          </div>
        </div>

        <div className="mx-auto grid max-w-7xl grid-cols-1 gap-12 px-4 py-14 sm:px-6 lg:grid-cols-[15rem_minmax(0,1fr)] lg:gap-16 lg:px-8 lg:py-16">
          {/* Sidebar */}
          <aside className="lg:sticky lg:top-24 lg:max-h-[calc(100dvh-7rem)] lg:self-start lg:overflow-y-auto">
            <details className="group rounded-md border border-line bg-panel lg:hidden">
              <summary className="flex cursor-pointer list-none items-center justify-between px-4 py-3 font-mono text-[11px] uppercase tracking-[0.18em] text-bone">
                On this page
                <span aria-hidden="true" className="text-signal transition-transform group-open:rotate-45">
                  +
                </span>
              </summary>
              <TocList className="border-t border-line px-4 pb-4" />
            </details>
            <TocList className="hidden lg:block" />
          </aside>

          {/* Content */}
          <article className="min-w-0">
            {/* ── Getting started ───────────────────────────────────── */}
            <Section id="requirements" index="1.1" title="Requirements">
              <ul className="mt-2 max-w-3xl space-y-3 text-[15px] leading-relaxed text-ash">
                <li className="flex gap-3">
                  <span className="mt-2.5 h-px w-3 shrink-0 bg-signal" />
                  <span>
                    <B>Docker Engine with Compose v2</B> (the <C>docker compose</C> plugin).
                  </span>
                </li>
                <li className="flex gap-3">
                  <span className="mt-2.5 h-px w-3 shrink-0 bg-signal" />
                  <span>
                    <B>A Linux host</B> for production storage — Unraid, TrueNAS SCALE, Proxmox, or any
                    Debian/Ubuntu box. Mount propagation and inode semantics are Linux features.
                  </span>
                </li>
                <li className="flex gap-3">
                  <span className="mt-2.5 h-px w-3 shrink-0 bg-signal" />
                  <span>
                    <B>Local disk for <C>./data</C></B> — the SQLite index and WebP thumbnails. Keep it
                    off network shares: SQLite WAL relies on shared memory that NFS and SMB cannot
                    provide.
                  </span>
                </li>
                <li className="flex gap-3">
                  <span className="mt-2.5 h-px w-3 shrink-0 bg-signal" />
                  <span>
                    Nothing else. The backend image already bundles <C>ffmpeg</C>,{" "}
                    <C>tesseract-ocr</C>, and <C>poppler-utils</C>, and runs as an unprivileged{" "}
                    <C>taog</C> user.
                  </span>
                </li>
              </ul>
            </Section>

            <Section id="quickstart" index="1.2" title="Quickstart">
              <P>Clone the repository and start both services. The first run builds the Go backend and the Next.js studio images.</P>
              <CodeBlock className="mt-5" lang="bash" label="shell" code={`$ ${QUICKSTART}`} />
              <P>Confirm the API is healthy and the database is in WAL mode:</P>
              <CodeBlock
                className="mt-5"
                lang="bash"
                label="shell"
                code={`$ curl -s http://localhost:8115/api/v1/health`}
              />
              <CodeBlock
                className="mt-3"
                lang="json"
                label="response · 200"
                copy={false}
                code={`{"status":"ok","service":"taog","version":"${VERSION}","db":"wal"}`}
              />
              <P>
                Then open the studio at <C>http://localhost:8116</C>. After pulling new commits,
                rebuild with <C>docker compose up -d --build</C>.
              </P>
            </Section>

            <Section id="ports" index="1.3" title="Ports">
              <Table
                head={["Host port", "Service", "Serves"]}
                rows={[
                  [
                    <C key="p">8115</C>,
                    "taog-backend",
                    <>
                      REST <C>/api/v1/*</C>, SSE <C>/api/v1/events</C>, MCP <C>POST /mcp</C>
                    </>,
                  ],
                  [<C key="p">8116 → 3000</C>, "taog-frontend", "Next.js studio UI"],
                ]}
              />
              <P>
                To move the backend, change <C>TAOG_ADDR</C> and the matching <C>ports</C> entry
                together.
              </P>
            </Section>

            <Section id="compose" index="1.4" title="Compose file">
              <P>The stack shipped in the repository root:</P>
              <CodeBlock className="mt-5" lang="yaml" label="docker-compose.yml" code={COMPOSE} />
              <Callout tone="signal" title="Browsing from another machine">
                <C>NEXT_PUBLIC_API_URL</C> is baked into the studio at build time and is called by
                your <em>browser</em>, not by the container. If you open the studio from anywhere
                other than the Docker host, set both the build arg and the environment value to an
                address your browser can reach — for example <C>http://nas.lan:8115</C> or your
                reverse-proxy hostname — then run <C>docker compose up -d --build</C>.
              </Callout>
            </Section>

            {/* ── Configuration ─────────────────────────────────────── */}
            <Section id="environment" index="2.1" title="Environment variables">
              <P>
                All configuration is read from the environment of <C>taog-backend</C> at startup.
                Empty values fall back to the defaults below.
              </P>
              <Table
                head={["Variable", "Default", "Status", "Purpose"]}
                rows={[
                  [
                    <C key="v">TAOG_ADDR</C>,
                    <C key="d">:8115</C>,
                    <StatusPill key="s" status="live" />,
                    "Listen address for REST, SSE, and MCP.",
                  ],
                  [
                    <C key="v">TAOG_DB_PATH</C>,
                    <C key="d">./data/taog.db</C>,
                    <StatusPill key="s" status="live" />,
                    <>
                      SQLite database file; WAL and SHM sidecars live beside it. Compose sets{" "}
                      <C>/data/taog.db</C>.
                    </>,
                  ],
                  [
                    <C key="v">TAOG_THUMB_DIR</C>,
                    <C key="d">./data/thumbs</C>,
                    <StatusPill key="s" status="live" />,
                    <>
                      WebP thumbnails and video filmstrip sprites. Compose sets <C>/data/thumbs</C>.
                    </>,
                  ],
                  [
                    <C key="v">TAOG_QUARANTINE_DIR</C>,
                    <C key="d">./data/quarantine</C>,
                    <StatusPill key="s" status="live" />,
                    <>
                      Destination for the <C>quarantine</C> remediation mode. Files keep their
                      relative path so they can be moved back. Compose sets <C>/data/quarantine</C>.
                    </>,
                  ],
                  [
                    <C key="v">TAOG_MOUNT_ROOT</C>,
                    <C key="d">/mnt</C>,
                    <StatusPill key="s" status="live" />,
                    <>
                      Container path where host and NAS storage is bind-mounted. Source{" "}
                      <C>root_path</C> values live beneath it.
                    </>,
                  ],
                  [
                    <C key="v">TAOG_SCAN_CONCURRENCY</C>,
                    <C key="d">4</C>,
                    <StatusPill key="s" status="live" />,
                    <>
                      Global scan worker count. Integers ≥ 1; anything else falls back to <C>4</C>.
                      Each source also throttles its own mount via <C>io_concurrency</C>.
                    </>,
                  ],
                  [
                    <C key="v">TAOG_EXCLUDE_DIRS</C>,
                    "built-in list",
                    <StatusPill key="s" status="live" />,
                    <>
                      Comma-separated directory exclude patterns skipped during scans (for example{" "}
                      <C>.Trash-1000,node_modules</C>). Set <C>none</C> to disable defaults.
                    </>,
                  ],
                  [
                    <C key="v">TAOG_CORS_ORIGIN</C>,
                    <C key="d">*</C>,
                    <StatusPill key="s" status="live" />,
                    <>
                      Sent as <C>Access-Control-Allow-Origin</C>. Pin it to the studio origin when the
                      API is reachable beyond localhost.
                    </>,
                  ],
                  [
                    <C key="v">TAOG_WEBHOOK_URL</C>,
                    "—",
                    <StatusPill key="s" status="live" />,
                    "Optional webhook or ntfy endpoint for bit-rot, scan, and remediation alerts.",
                  ],
                  [
                    <C key="v">TAOG_API_KEY</C>,
                    "—",
                    <StatusPill key="s" status="live" />,
                    <>
                      Optional token required via <C>Authorization: Bearer</C> or <C>X-API-Key</C>{" "}
                      on mutating REST calls and <C>POST /mcp</C>. <C>GET /api/v1/health</C> stays open.
                    </>,
                  ],
                  [
                    <C key="v">NEXT_PUBLIC_API_URL</C>,
                    <C key="d">http://localhost:8115</C>,
                    <StatusPill key="s" status="live" />,
                    "Studio only: build-time API base URL compiled into the browser bundle (empty uses Next.js proxy rewrites).",
                  ],
                ]}
              />
            </Section>

            <Section id="mounts" index="2.2" title="Read-only host & NAS mounts">
              <P>
                Indexing, search, hashing, duplicate analysis, and bit-rot scrubbing only ever{" "}
                <B>read</B>. Bind every data path with <C>:ro</C> so the kernel — not application
                logic — guarantees your files cannot be modified.
              </P>
              <CodeBlock className="mt-5" lang="yaml" label="docker-compose.yml · taog-backend" code={MOUNTS} />

              <H3>What the flags do</H3>
              <Table
                head={["Flag", "Effect"]}
                rows={[
                  [
                    <C key="f">ro</C>,
                    <>
                      The mount is read-only inside the container. Writes fail with <C>EROFS</C> no
                      matter what any API call or UI action requests.
                    </>,
                  ],
                  [
                    <C key="f">rslave</C>,
                    <>
                      Recursive, one-way propagation from host to container. Shares that mount{" "}
                      <em>after</em> Taog starts — autofs NFS, SMB, USB disks, an Unraid array coming
                      online after Docker — appear inside the container without a restart. Nothing
                      mounted inside the container leaks back to the host.
                    </>,
                  ],
                ]}
              />

              <H3>Checking propagation</H3>
              <P>
                <C>rslave</C> only receives events if the host path sits on a shared mount. systemd
                makes <C>/</C> shared by default; verify, and fix if needed:
              </P>
              <CodeBlock
                className="mt-5"
                lang="bash"
                label="host shell"
                code={`$ findmnt -o TARGET,PROPAGATION /mnt\n# PROPAGATION should read "shared". If it says "private":\n$ sudo mount --make-rshared /mnt`}
              />
              <P>
                Docker Desktop on macOS and Windows does not support propagation flags on host paths —
                use plain <C>:ro</C> there. Bind mounts preserve device and inode numbers, which is
                what lets Taog recognize existing hardlinks across paths.
              </P>

              <Callout tone="signal" title="Healing and remediation need write access">
                Self-healing a rotted file and every remediation mode write to disk. Keep scan
                mounts <C>:ro</C> and grant a separate read-write bind only for the paths you intend
                to remediate. Anything still mounted <C>:ro</C> is the strongest Protected Path there
                is.
              </Callout>
            </Section>

            <Section id="sources" index="2.3" title="Registering sources">
              <P>
                A source is a named root to index. <C>root_path</C> is a <B>container</B> path, so it
                lives under <C>TAOG_MOUNT_ROOT</C>.
              </P>
              <CodeBlock
                className="mt-5"
                lang="bash"
                label="shell"
                code={`$ curl -sS -X POST http://localhost:8115/api/v1/sources \\\n    -H 'Content-Type: application/json' \\\n    -d '{"name":"media","host":"nas-01","root_path":"/mnt/user/media","io_concurrency":2}'`}
              />
              <Table
                head={["Field", "Type", "Required", "Notes"]}
                rows={[
                  [<C key="f">name</C>, "string", "yes", "Unique display name. A duplicate returns 409."],
                  [<C key="f">host</C>, "string", "yes", <>Host label shown in results, e.g. <C>nas-01</C>.</>],
                  [<C key="f">root_path</C>, "string", "yes", "Absolute container path to index."],
                  [<C key="f">io_concurrency</C>, "integer", "no", <>Parallel I/O for this mount. Values below 1 become <C>2</C>.</>],
                  [<C key="f">cron_schedule</C>, "string", "no", <>Validated 5-field cron expression (or <C>@hourly</C>, <C>@daily</C>, <C>@weekly</C>, <C>@monthly</C>, <C>@yearly</C>). Executed automatically by the built-in scheduler with post-scan snapshot capture.</>],
                ]}
              />
              <P>
                Unknown fields are rejected, and leading or trailing whitespace is trimmed from every
                string. Use <C>PATCH /api/v1/sources/&#123;id&#125;</C> to edit fields or toggle{" "}
                <C>enabled</C>, and <C>DELETE /api/v1/sources/&#123;id&#125;</C> to remove an idle source
                and its indexed rows in 500-row batches.
              </P>
            </Section>

            {/* ── API reference ─────────────────────────────────────── */}
            <Section id="conventions" index="3.1" title="Conventions">
              <Table
                head={["Topic", "Behavior"]}
                rows={[
                  ["Base URL", <C key="v">http://&lt;host&gt;:8115</C>],
                  ["Format", <>JSON in and out. Errors are <C>{`{"error":"message"}`}</C> with a 4xx/5xx status.</>],
                  ["Body limit", "Request bodies are capped at 1 MiB."],
                  [
                    "CORS",
                    <>
                      <C>Access-Control-Allow-Origin</C> from <C>TAOG_CORS_ORIGIN</C>; methods{" "}
                      <C>GET, POST, PUT, PATCH, DELETE, OPTIONS</C>; headers{" "}
                      <C>Content-Type, Authorization, X-API-Key</C>. Preflight <C>OPTIONS</C> returns 204.
                    </>,
                  ],
                  ["Timestamps", <>RFC 3339 UTC, e.g. <C>2026-11-27T19:02:11Z</C>.</>],
                ]}
              />
              <Callout tone="signal" title="Optional API key authentication">
                Set <C>TAOG_API_KEY</C> to require <C>Authorization: Bearer &lt;key&gt;</C> or{" "}
                <C>X-API-Key: &lt;key&gt;</C> on all mutating endpoints and <C>POST /mcp</C>.{" "}
                <C>GET /api/v1/health</C> stays unauthenticated and reports <C>auth_required</C> so
                the studio displays a header key prompt only when enabled.
              </Callout>
            </Section>

            <Section id="rest" index="3.2" title="REST endpoints">
              <Endpoint method="GET" path="/api/v1/health" summary="Liveness and database probe. db reports SQLite's journal mode in lowercase.">
                <CodeBlock
                  className="mt-4"
                  lang="json"
                  label="200 · ok"
                  copy={false}
                  code={`{ "status": "ok", "service": "taog", "version": "${VERSION}", "db": "wal" }`}
                />
                <CodeBlock
                  className="mt-3"
                  lang="json"
                  label="503 · database unreachable"
                  copy={false}
                  code={`{ "status": "degraded", "service": "taog", "version": "${VERSION}", "db": "error" }`}
                />
              </Endpoint>

              <Endpoint method="GET" path="/api/v1/stats" summary="Index-wide counters for dashboards and agents.">
                <CodeBlock
                  className="mt-4"
                  lang="json"
                  label="200"
                  copy={false}
                  code={`{\n  "source_count": 3,\n  "file_count": 4812337,\n  "total_bytes": 38620000000000,\n  "protected_path_count": 2,\n  "bitrot_open_count": 1\n}`}
                />
                <Codes items={[["500", '{"error":"failed to load stats"}']]} />
              </Endpoint>

              <Endpoint method="GET" path="/api/v1/sources" summary="Every registered source.">
                <CodeBlock
                  className="mt-4"
                  lang="json"
                  label="200"
                  copy={false}
                  code={`{\n  "sources": [\n    {\n      "id": 1,\n      "name": "media",\n      "host": "nas-01",\n      "root_path": "/mnt/user/media",\n      "enabled": true,\n      "io_concurrency": 2,\n      "cron_schedule": "",\n      "last_scan_at": null,\n      "created_at": "2026-11-27T19:02:11Z"\n    }\n  ]\n}`}
                />
                <Codes items={[["500", '{"error":"failed to list sources"}']]} />
              </Endpoint>

              <Endpoint method="POST" path="/api/v1/sources" summary="Register a source. See Registering sources for the body schema.">
                <CodeBlock
                  className="mt-4"
                  lang="json"
                  label="request body"
                  code={`{ "name": "media", "host": "nas-01", "root_path": "/mnt/user/media", "io_concurrency": 2 }`}
                />
                <Codes
                  items={[
                    ["201", "The created source, same shape as an entry in GET /api/v1/sources"],
                    ["400", '{"error":"invalid JSON payload"} — malformed JSON or unknown field'],
                    ["400", '{"error":"name, host, and root_path are required"}'],
                    ["409", '{"error":"source name already exists"}'],
                    ["500", '{"error":"failed to create source"}'],
                  ]}
                />
              </Endpoint>

              <Endpoint method="PATCH" path="/api/v1/sources/{id}" summary="Partially update name, host, root_path, enabled, io_concurrency (1–64), or cron_schedule.">
                <Codes
                  items={[
                    ["200", "The updated source"],
                    ["400", "Invalid ID, malformed JSON, empty required field, or invalid cron_schedule"],
                    ["404", '{"error":"source not found"}'],
                    ["409", '{"error":"source name already exists"}'],
                  ]}
                />
              </Endpoint>

              <Endpoint method="DELETE" path="/api/v1/sources/{id}" summary="Remove an idle source and delete its files in 500-row batches so FTS5 triggers stay responsive.">
                <Codes
                  items={[
                    ["200", '{"deleted":true,"id":1}'],
                    ["404", '{"error":"source not found"}'],
                    ["409", '{"error":"cannot delete source while a job is running"}'],
                  ]}
                />
              </Endpoint>

              <H3>Full REST surface</H3>
              <Table
                head={["Group", "Endpoints", "Notes"]}
                rows={[
                  [
                    "Jobs & Scans",
                    <>
                      <C>POST/DELETE /api/v1/sources/&#123;id&#125;/scan</C> · <C>GET /api/v1/jobs</C> ·{" "}
                      <C>DELETE /api/v1/jobs/&#123;id&#125;</C>
                    </>,
                    <>Cancelable background jobs with SSE events. Heavy engine <C>POST .../run</C> routes accept <C>?async=true</C>.</>,
                  ],
                  [
                    "Search & Files",
                    <>
                      <C>GET /api/v1/search</C> · <C>GET /api/v1/files/&#123;id&#125;</C> ·{" "}
                      <C>GET /api/v1/thumbs/&#123;shard&#125;/&#123;file&#125;</C>
                    </>,
                    <>Weighted FTS5 search with <C>q</C>, <C>scope</C>, <C>source_id</C>, <C>ext</C>, <C>mime</C>, <C>min_size</C>, <C>max_size</C>, <C>limit</C>, <C>offset</C>.</>,
                  ],
                  [
                    "Analytics",
                    <>
                      <C>GET /api/v1/analytics/treemap</C> · <C>size-distribution</C> · <C>file-types</C> ·{" "}
                      <C>dir-files</C> · <C>growth</C> · <C>tiers</C> · <C>POST .../snapshots</C>
                    </>,
                    "Covering-index queries returning tier breakdowns, 9 logarithmic Pareto brackets, top extensions, and snapshot growth deltas.",
                  ],
                  [
                    "Dedup & Media",
                    <>
                      <C>GET/POST /api/v1/dedup/exact</C> · <C>folders</C> ·{" "}
                      <C>/api/v1/media/similar</C>
                    </>,
                    <>Exact BLAKE3, Merkle folder clones, and pHash/audio clustering with optional <C>limit</C>/<C>offset</C> pagination and <C>total</C>.</>,
                  ],
                  [
                    "Integrity",
                    <>
                      <C>POST /api/v1/integrity/scrub</C> · <C>inspect</C> · <C>GET .../bitrot</C> ·{" "}
                      <C>POST .../bitrot/&#123;id&#125;/heal</C> · <C>GET .../issues</C>
                    </>,
                    <>Scrub, donor-verified self-healing, and paginated health issues filtered by <C>kind=corrupt|mismatch</C>.</>,
                  ],
                  [
                    "Guards & Remediation",
                    <>
                      <C>/api/v1/protected-paths</C> · <C>/api/v1/tags</C> ·{" "}
                      <C>/api/v1/files/&#123;id&#125;/tags</C> · <C>POST /api/v1/remediate</C>
                    </>,
                    <>6-mode planner (<C>dry_run</C> first) enforcing Protected Paths and <C>#keep-forever</C> tags.</>,
                  ],
                ]}
              />
            </Section>

            <Section id="sse" index="3.3" title="Server-sent events">
              <Endpoint
                method="GET"
                path="/api/v1/events"
                summary="A long-lived text/event-stream with Cache-Control: no-cache. A ready event is sent on connect, then a comment keepalive every 25 seconds until the client disconnects."
              >
                <CodeBlock className="mt-4" lang="bash" label="shell" code={`$ curl -N http://localhost:8115/api/v1/events`} />
                <CodeBlock
                  className="mt-3"
                  lang="text"
                  label="stream"
                  copy={false}
                  code={`event: ready\ndata: {"status":"connected","service":"taog"}\n\n: keepalive`}
                />
                <CodeBlock
                  className="mt-3"
                  lang="js"
                  label="browser"
                  code={`const events = new EventSource("http://localhost:8115/api/v1/events");\n\nevents.addEventListener("ready", (e) => {\n  console.log(JSON.parse(e.data)); // { status: "connected", service: "taog" }\n});`}
                />
              </Endpoint>
              <P>
                Scan progress, duplicate groups, bit-rot detections, and heals join <C>ready</C> on
                this stream as the studio is wired up. Clients should ignore event types they do not
                recognize.
              </P>
            </Section>

            <Section id="mcp" index="3.4" title="MCP · JSON-RPC 2.0">
              <P>
                <C>POST /mcp</C> accepts one JSON-RPC 2.0 request per HTTP call and answers with{" "}
                <C>application/json</C>. Any agent or script that can POST JSON can use it.
              </P>
              <Table
                head={["Method", "Status", "Result"]}
                rows={[
                  [
                    <C key="m">initialize</C>,
                    <StatusPill key="s" status="live" />,
                    <>
                      <C>protocolVersion</C> <C>2024-11-05</C>, <C>serverInfo</C>, and{" "}
                      <C>capabilities.tools</C>.
                    </>,
                  ],
                  [<C key="m">tools/list</C>, <StatusPill key="s" status="live" />, "The registered tool catalog with JSON Schema inputs."],
                  [<C key="m">tools/call</C>, <StatusPill key="s" status="live" />, "Executes any registered MCP tool and returns JSON text content."],
                ]}
              />

              <H3>initialize</H3>
              <CodeBlock
                className="mt-4"
                lang="bash"
                label="shell"
                code={`$ curl -sS http://localhost:8115/mcp \\\n    -H 'Content-Type: application/json' \\\n    -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}'`}
              />
              <CodeBlock
                className="mt-3"
                lang="json"
                label="response"
                copy={false}
                code={`{\n  "jsonrpc": "2.0",\n  "id": 1,\n  "result": {\n    "protocolVersion": "2024-11-05",\n    "serverInfo": { "name": "taog", "version": "${VERSION}" },\n    "capabilities": { "tools": {} }\n  }\n}`}
              />

              <H3>tools/list</H3>
              <CodeBlock
                className="mt-4"
                lang="bash"
                label="shell"
                code={`$ curl -sS http://localhost:8115/mcp \\\n    -H 'Content-Type: application/json' \\\n    -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'`}
              />
              <CodeBlock className="mt-3" lang="json" label="response" copy={false} code={TOOLS_LIST} />

              <H3>Tool catalog</H3>
              <Table
                head={["Tool", "Arguments", "Status"]}
                rows={[
                  [<C key="t">taog_search_files</C>, <C key="a">query, scope?, source_id?, ext?, limit?</C>, <StatusPill key="s" status="live" />],
                  [<C key="t">taog_storage_growth</C>, <C key="a">window?: &quot;24h&quot; | &quot;7d&quot; | &quot;30d&quot;</C>, <StatusPill key="s" status="live" />],
                  [<C key="t">taog_reclaimable_summary</C>, "none", <StatusPill key="s" status="live" />],
                  [<C key="t">taog_bitrot_status</C>, <C key="a">status?: &quot;open&quot; | &quot;healed&quot;</C>, <StatusPill key="s" status="live" />],
                  [<C key="t">taog_storage_tiers</C>, "none", <StatusPill key="s" status="live" />],
                ]}
              />
              <P>
                All five tools are live in both <C>tools/list</C> and <C>tools/call</C>.
              </P>

              <H3>Errors</H3>
              <Table
                head={["Code", "Message", "When"]}
                rows={[
                  [<C key="c">-32700</C>, "parse error", <>The body is not valid JSON. HTTP 400, <C>id</C> is <C>null</C>.</>],
                  [<C key="c">-32601</C>, "method not found", "Unknown or not-yet-implemented method. HTTP 200."],
                ]}
              />

              <H3>From an agent</H3>
              <CodeBlock
                className="mt-4"
                lang="js"
                label="node / browser"
                code={`const res = await fetch("http://localhost:8115/mcp", {\n  method: "POST",\n  headers: { "Content-Type": "application/json" },\n  body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/list" }),\n});\n\nconst { result } = await res.json();\nconsole.log(result.tools.map((t) => t.name));`}
              />
            </Section>

            {/* ── Safety model ──────────────────────────────────────── */}
            <Section id="safety" index="4.1" title="Layers of protection">
              <P>
                Taog is designed so that the destructive half of storage management is the hardest
                half to trigger by accident. Protection is layered from the kernel up — each layer
                holds even if the one above it fails.
              </P>
              <ol className="mt-6 max-w-3xl overflow-hidden rounded-md border border-line">
                {(
                  [
                    ["Read-only mounts", "Kernel", "live", "Data mounted :ro cannot be written, full stop."],
                    ["Protected Paths", "Index + planner", "live", "Reference-only directories are never remediation targets."],
                    ["#keep-forever tags", "Index + planner", "live", "Pinned files are excluded from every plan."],
                    ["Dry-run plans", "Planner", "live", "Every action is previewed with exact ops and bytes first."],
                    ["Donor verification", "Self-healer", "live", "Healing copies only bytes that verify on disk."],
                  ] as [string, string, Status, string][]
                ).map(([name, by, status, text], i) => (
                  <li
                    key={name}
                    className="grid grid-cols-[2.5rem_minmax(0,1fr)] border-b border-line bg-panel last:border-b-0 sm:grid-cols-[2.5rem_12rem_minmax(0,1fr)_auto] sm:items-center"
                  >
                    <span className="row-span-3 self-stretch border-r border-line py-3.5 text-center font-mono text-[12px] text-signal sm:row-span-1">
                      L{i + 1}
                    </span>
                    <span className="px-4 pt-3.5 sm:py-3.5">
                      <span className="block text-[14.5px] font-medium text-bone">{name}</span>
                      <span className="block font-mono text-[10.5px] uppercase tracking-[0.14em] text-ash">{by}</span>
                    </span>
                    <span className="col-start-2 px-4 pb-1 text-[13.5px] leading-relaxed text-ash sm:col-start-auto sm:py-3.5">
                      {text}
                    </span>
                    <span className="col-start-2 px-4 pb-3.5 sm:col-start-auto sm:py-3.5">
                      <StatusPill status={status} />
                    </span>
                  </li>
                ))}
              </ol>
              <P>
                The <C>protected_paths</C>, <C>tags</C>, and <C>file_tags</C> tables already exist in
                the v{VERSION} schema and <C>/api/v1/stats</C> reports <C>protected_path_count</C>;
                planner enforcement arrives with T8.
              </P>
            </Section>

            <Section id="protected-paths" index="4.2" title="Protected Paths" status="live">
              <P>
                A Protected Path is a <B>reference-only</B> directory. Files beneath it can be the
                keeper in a duplicate group — never the target. Every remediation plan is validated
                against <C>protected_paths</C> before a single filesystem call is made.
              </P>
              <P>
                Good candidates: the canonical photo library, a backup target, and anything another
                tool manages — such as a media library hardlinked to a torrent client&apos;s seeding
                directory.
              </P>
            </Section>

            <Section id="virtual-tags" index="4.3" title="#keep-forever virtual tags" status="live">
              <P>
                Tags live in the index, never on disk: no extended attributes, no sidecar files, no
                renames. <C>#keep-forever</C> pins a file so it is excluded from every remediation plan
                regardless of mode or auto-selection rule. <C>#archive</C> marks intentional cold
                storage.
              </P>
              <P>
                Auto-selection rules — <B>Keep Newest</B>, <B>Keep Oldest</B>,{" "}
                <B>Keep Highest Resolution</B>, and <B>Path Priority</B> — choose the keeper in each
                duplicate group. Protected Paths and <C>#keep-forever</C> always win over a rule.
              </P>
            </Section>

            <Section id="remediation" index="4.4" title="Dry-run remediation" status="live">
              <P>
                Every action is expressed as a plan. Submit it with <C>dry_run: true</C> to receive
                the validated operation list and byte totals without touching disk, review it, then
                submit the same plan with <C>dry_run: false</C>.
              </P>
              <CodeBlock
                className="mt-5"
                lang="json"
                label="remediate.Plan"
                code={`{\n  "mode": "quarantine",\n  "target_paths": ["/mnt/user/photos/dupes/IMG_0412 (1).CR3"],\n  "dry_run": true\n}`}
              />
              <Table
                head={["Mode", "Effect", "Reversible"]}
                rows={[
                  [<C key="m">quarantine</C>, <>Moves the file into <C>TAOG_QUARANTINE_DIR</C>, preserving its relative path.</>, "Yes — move it back"],
                  [<C key="m">hardlink</C>, "Replaces the duplicate with a hardlink to the keeper. Same filesystem only.", "Content preserved"],
                  [<C key="m">symlink</C>, "Replaces the duplicate with a symlink to the keeper.", "Content preserved"],
                  [<C key="m">delete</C>, "Unlinks the duplicate.", <span key="r" className="text-fault">No</span>],
                  [<C key="m">fix_extension</C>, "Renames the file to the extension that matches its sniffed MIME type.", "Yes — rename back"],
                  [<C key="m">heal_bitrot</C>, "Restores rotted bytes from a verified donor (see below).", "Restores the original"],
                ]}
              />
            </Section>

            <Section id="bitrot" index="4.5" title="Bit-rot donor verification" status="live">
              <P>
                A scrub re-hashes each indexed file with streaming BLAKE3. A mismatch is recorded as
                bit-rot <B>only</B> when size and mtime match the index before, during, and after a
                complete read and the file was not swapped mid-read. Anything else — edited,
                replaced, written while hashing — counts as a legitimate change and waits for the
                next scan. Detections persist even if the scrub is cancelled.
              </P>
              <H3>The healing pipeline</H3>
              <ol className="mt-5 max-w-3xl space-y-px overflow-hidden rounded-md border border-line bg-line">
                {HEAL_STEPS.map(([title, body], i) => (
                  <li key={title} className="grid grid-cols-[2.5rem_minmax(0,1fr)] bg-panel">
                    <span className="border-r border-line pt-4 text-center font-mono text-[12px] text-signal">
                      {String(i + 1).padStart(2, "0")}
                    </span>
                    <div className="px-4 py-4">
                      <p className="text-[14.5px] font-medium text-bone">{title}</p>
                      <p className="mt-1 text-[14px] leading-relaxed text-ash">{body}</p>
                    </div>
                  </li>
                ))}
              </ol>
              <Callout tone="verified" title="When no donor verifies">
                The heal stops with <C>ErrNoHealthyDuplicate</C>, the event stays open, and the
                corrupted file is left exactly as it was. Healing an already-healed event returns{" "}
                <C>ErrAlreadyHealed</C>.
              </Callout>
            </Section>

            {/* ── Operations ────────────────────────────────────────── */}
            <Section id="reverse-proxy" index="5.1" title="Reverse proxy">
              <P>
                Server-sent events need response buffering disabled, or updates arrive in delayed
                bursts. The 25-second keepalive keeps idle streams under typical 60-second proxy
                timeouts.
              </P>
              <CodeBlock className="mt-5" lang="nginx" label="nginx · SWAG" code={NGINX} />
              <P>
                When the studio and API share one public hostname, rebuild the studio with{" "}
                <C>NEXT_PUBLIC_API_URL</C> set to that hostname and pin <C>TAOG_CORS_ORIGIN</C> to it.
              </P>
            </Section>

            <Section id="troubleshooting" index="5.2" title="Troubleshooting">
              <Table
                head={["Symptom", "Fix"]}
                rows={[
                  [
                    "Backend exits on start with a database error",
                    <>
                      The container runs as the unprivileged <C>taog</C> user (UID 1000). If Docker
                      created <C>./data</C> as root, hand it over: <C>sudo chown -R 1000:1000 ./data</C>.
                    </>,
                  ],
                  [
                    "Studio shows BACKEND OFFLINE",
                    <>
                      Your browser cannot reach <C>NEXT_PUBLIC_API_URL</C>. See{" "}
                      <Link href="#compose" className="text-bone underline decoration-line underline-offset-4 hover:decoration-signal">
                        Browsing from another machine
                      </Link>
                      .
                    </>,
                  ],
                  [
                    "Health returns 503 degraded",
                    <>The SQLite file is unreachable or locked. Check that <C>TAOG_DB_PATH</C> is on local disk.</>,
                  ],
                  [
                    "New NAS shares are missing inside the container",
                    <>
                      The host path is not a shared mount. See{" "}
                      <Link href="#mounts" className="text-bone underline decoration-line underline-offset-4 hover:decoration-signal">
                        Checking propagation
                      </Link>
                      .
                    </>,
                  ],
                  ["Live events arrive in bursts", <>Disable proxy buffering for <C>/api/v1/events</C>.</>],
                ]}
              />
            </Section>

            <Section id="from-source" index="5.3" title="Build from source">
              <div className="mt-2 grid grid-cols-1 gap-4 xl:grid-cols-2">
                <CodeBlock
                  lang="bash"
                  label="backend · Go 1.25+"
                  code={`$ cd backend\n$ CGO_ENABLED=0 go test ./...\n$ CGO_ENABLED=0 go run ./cmd/server`}
                />
                <CodeBlock
                  lang="bash"
                  label="studio · Node.js 24+"
                  code={`$ cd frontend\n$ npm install\n$ npm run typecheck\n$ npm run dev`}
                />
              </div>
              <P>
                The backend is pure Go (<C>modernc.org/sqlite</C>, <C>lukechampine.com/blake3</C>) and
                cross-compiles without a C toolchain. Issues and pull requests are welcome on{" "}
                <a
                  href={REPO_URL}
                  target="_blank"
                  rel="noreferrer"
                  className="text-bone underline decoration-line underline-offset-4 hover:decoration-signal"
                >
                  GitHub
                </a>
                .
              </P>
            </Section>
          </article>
        </div>
      </main>

      <SiteFooter />
    </>
  );
}

function TocList({ className = "" }: { className?: string }) {
  return (
    <nav aria-label="Documentation sections" className={className}>
      {TOC.map((group) => (
        <div key={group.group} className="mt-6 first:mt-4 lg:first:mt-0">
          <p className="font-mono text-[10.5px] uppercase tracking-[0.2em] text-signal">{group.group}</p>
          <ul className="mt-2.5 space-y-0.5 border-l border-line">
            {group.items.map(([id, label]) => (
              <li key={id}>
                <a
                  href={`#${id}`}
                  className="-ml-px block border-l border-transparent py-1 pl-3.5 text-[13.5px] text-ash transition-colors hover:border-signal hover:text-bone"
                >
                  {label}
                </a>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </nav>
  );
}
