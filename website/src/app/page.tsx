import Link from "next/link";
import { GitHubIcon, SectionHeader, StatusPill, type Status } from "@/components/Brand";
import { CodeBlock } from "@/components/CodeBlock";
import { CopyButton } from "@/components/CopyButton";
import { McpExplorer } from "@/components/McpExplorer";
import { SiteFooter } from "@/components/SiteFooter";
import { SiteHeader } from "@/components/SiteHeader";
import { TelemetryPanel } from "@/components/TelemetryPanel";
import { QUICKSTART, REPO_URL, VERSION } from "@/lib/site";

/* ------------------------------------------------------------------------ */
/* Content                                                                   */
/* ------------------------------------------------------------------------ */

const NAMEPLATE = [
  { k: "Runtime", v: "Go · CGO_ENABLED=0" },
  { k: "Index", v: "SQLite WAL + FTS5" },
  { k: "Digest", v: "BLAKE3-256" },
  { k: "Perceptual", v: "64-bit dHash · pHash" },
  { k: "Ports", v: ":8115 API · :8116 Studio" },
  { k: "License", v: "MIT" },
];

type Subsystem = {
  code: string;
  name: string;
  body: string;
  spec: string;
  status: Status;
  milestone: string;
};

const SUBSYSTEMS: Subsystem[] = [
  {
    code: "01",
    name: "Incremental Walker",
    body: "Every file is keyed on (device_id, inode, size, mtime), so re-scans skip what has not changed. Per-mount I/O concurrency keeps spinning arrays and NAS links from thrashing each other.",
    spec: "TAOG_SCAN_CONCURRENCY · multi-host · NAS shares · VMs",
    status: "live",
    milestone: "T3",
  },
  {
    code: "02",
    name: "FTS5 · OCR · Subtitle · Archive Search",
    body: "One SQLite FTS5 corpus over filenames, paths, EXIF and media tags, source and config text, Tesseract OCR from images and scanned PDFs, embedded .srt/.ass subtitles, and .zip/.tar.gz/.7z listings.",
    spec: "files_fts · built for sub-100 ms queries",
    status: "live",
    milestone: "T3",
  },
  {
    code: "03",
    name: "WebP Thumbnails & Video Filmstrips",
    body: "Compact WebP previews and 4-frame hover filmstrip sprite sheets are generated inside the same scan pass — no separate thumbnailer daemon, no second walk.",
    spec: "TAOG_THUMB_DIR · ffmpeg keyframe sprites",
    status: "live",
    milestone: "T3",
  },
  {
    code: "04",
    name: "3-Stage BLAKE3 + Hardlinks",
    body: "Size buckets first, so unique sizes cost zero reads. Then a 4 KB edge hash over the first and last 2 KB. Then a full streaming BLAKE3. Files sharing (device_id, inode) are already hardlinked and report 0 B wasted.",
    spec: "size → edge-4K → BLAKE3-256 · inode-aware",
    status: "live",
    milestone: "T4",
  },
  {
    code: "05",
    name: "Merkle Whole-Folder Clones",
    body: "File digests roll up the directory tree, so a copied photo library collapses into a single Duplicate Directory Tree instead of forty thousand rows. Near-complete subset folders surface too.",
    spec: "dir_merkle · bottom-up digest rollup",
    status: "live",
    milestone: "T4",
  },
  {
    code: "06",
    name: "Perceptual dHash / pHash + Keyframes",
    body: "64-bit perceptual fingerprints catch resized, recompressed, and re-exported images within a Hamming distance of 8. ffmpeg keyframes extend the same matching to re-encoded video.",
    spec: "Hamming ≤ 8 · image + video",
    status: "live",
    milestone: "T5",
  },
  {
    code: "07",
    name: "Bit-Rot Self-Healer",
    body: "When a digest drifts while size and mtime stay identical, that is rot, not an edit. Taog restores the file from a duplicate whose bytes verify on disk — before, during, and after the copy.",
    spec: "verify → temp copy → verify → atomic rename → verify",
    status: "live",
    milestone: "T6",
  },
  {
    code: "08",
    name: "512 B Magic-Byte Inspector",
    body: "The first 512 bytes reveal the true MIME type: truncated JPEGs and PNGs, unplayable streams, broken PDFs and archives, and extensions that lie about what they hold.",
    spec: "is_corrupt · ext_mismatch · magic_mime",
    status: "live",
    milestone: "T6",
  },
  {
    code: "09",
    name: "Treemaps · Growth · Tiers",
    body: "Drill-down treemaps across every host, 24h / 7d / 30d snapshot deltas that name exactly which folders grew, and age tiers: Hot under 30 days, Warm under 6 months, Cold under 2 years, Frozen beyond.",
    spec: "snapshots · growth deltas · Hot/Warm/Cold/Frozen",
    status: "live",
    milestone: "T7",
  },
  {
    code: "10",
    name: "Safe 6-Mode Remediation · Protected Paths · MCP",
    body: "Quarantine, hardlink, symlink, delete, fix_extension, heal_bitrot — each planned as a dry run, never touching Protected Paths or #keep-forever files, with cancelable jobs, cron scheduling, optional API key auth, and JSON-RPC 2.0 MCP.",
    spec: "dry_run plans · protected_paths · TAOG_API_KEY · POST /mcp",
    status: "live",
    milestone: "T8+",
  },
];

const STAGES = [
  {
    code: "A",
    name: "Ingest",
    caption: "Walk mounts, sniff, render",
    items: [
      ["01", "Incremental walker"],
      ["08", "Magic-byte inspector"],
      ["03", "WebP previews & filmstrips"],
    ],
  },
  {
    code: "B",
    name: "Index",
    caption: "One searchable corpus",
    items: [
      ["02", "Filenames & paths"],
      ["02", "OCR · subtitles"],
      ["02", "Archive listings"],
    ],
  },
  {
    code: "C",
    name: "Analyze",
    caption: "Compare, verify, measure",
    items: [
      ["04", "3-stage BLAKE3"],
      ["05", "Merkle folder clones"],
      ["06", "Perceptual matching"],
      ["07", "Bit-rot scrubber"],
      ["09", "Treemaps · growth · tiers"],
    ],
  },
  {
    code: "D",
    name: "Act",
    caption: "Plan, dry-run, expose",
    items: [
      ["10", "6-mode remediation"],
      ["07", "Self-heal from donors"],
      ["10", "REST · SSE · MCP"],
    ],
  },
] as const;

const TABLES = [
  "sources",
  "files",
  "files_fts",
  "dir_merkle",
  "snapshots",
  "bitrot_events",
  "protected_paths",
  "tags",
  "file_tags",
];

type Mark = "full" | "partial" | "none" | "progress";

const TOOLS = [
  { name: "Taog", stack: "Go · SQLite · Next.js" },
  { name: "sist2", stack: "C · Elasticsearch / SQLite" },
  { name: "Diskover", stack: "Python · Elasticsearch · PHP" },
  { name: "Czkawka", stack: "Rust · desktop GUI / CLI" },
  { name: "rmlint", stack: "C · CLI" },
  { name: "Spacedrive", stack: "Rust · Tauri desktop app" },
];

const MATRIX: { capability: string; marks: [Mark, Mark, Mark, Mark, Mark, Mark] }[] = [
  { capability: "Persistent, queryable file index", marks: ["full", "full", "full", "none", "none", "full"] },
  { capability: "Full-text + OCR content search", marks: ["full", "full", "partial", "none", "none", "none"] },
  { capability: "Thumbnails & video previews", marks: ["full", "full", "none", "partial", "none", "full"] },
  { capability: "Exact duplicates, hardlink-aware", marks: ["full", "none", "partial", "full", "full", "partial"] },
  { capability: "Whole-folder duplicate trees", marks: ["full", "none", "none", "none", "full", "none"] },
  { capability: "Perceptual image & video similarity", marks: ["full", "none", "none", "full", "none", "none"] },
  { capability: "Broken-file & bad-extension inspector", marks: ["full", "none", "none", "full", "none", "none"] },
  { capability: "Bit-rot detection & self-healing", marks: ["full", "none", "none", "none", "none", "none"] },
  { capability: "Treemaps, growth deltas, age tiers", marks: ["full", "partial", "full", "none", "none", "none"] },
  { capability: "Reference paths & reviewable remediation", marks: ["full", "none", "partial", "full", "full", "none"] },
  { capability: "Built-in MCP endpoint for AI agents", marks: ["full", "none", "none", "none", "none", "none"] },
  { capability: "Self-hosted web UI", marks: ["full", "full", "full", "none", "none", "partial"] },
];

/* ------------------------------------------------------------------------ */
/* Pieces                                                                    */
/* ------------------------------------------------------------------------ */

function MatrixMark({ mark, primary }: { mark: Mark; primary: boolean }) {
  const label = {
    full: "Native",
    partial: "Partial, plugin, or paid tier",
    none: "Not offered",
    progress: "In progress (T8)",
  }[mark];
  if (mark === "full") {
    return (
      <span title={label} className={primary ? "text-verified" : "text-bone"}>
        <span aria-hidden="true">●</span>
        <span className="sr-only">{label}</span>
      </span>
    );
  }
  if (mark === "partial") {
    return (
      <span title={label} className="text-ash">
        <span aria-hidden="true">◐</span>
        <span className="sr-only">{label}</span>
      </span>
    );
  }
  if (mark === "progress") {
    return (
      <span title={label} className="inline-flex items-center gap-1.5 text-signal">
        <span aria-hidden="true">◐</span>
        <span className="text-[10px] tracking-[0.14em]">T8</span>
        <span className="sr-only">{label}</span>
      </span>
    );
  }
  return (
    <span title={label} className="text-line">
      <span aria-hidden="true">○</span>
      <span className="sr-only">{label}</span>
    </span>
  );
}

function Wrap({ children, className = "" }: { children: React.ReactNode; className?: string }) {
  return <div className={`mx-auto max-w-7xl px-4 sm:px-6 lg:px-8 ${className}`}>{children}</div>;
}

/* ------------------------------------------------------------------------ */
/* Page                                                                      */
/* ------------------------------------------------------------------------ */

export default function HomePage() {
  return (
    <>
      <SiteHeader page="home" />

      <main id="main">
        {/* ── Hero ─────────────────────────────────────────────────────── */}
        <section className="relative overflow-hidden border-b border-line">
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 bg-grid [mask-image:radial-gradient(ellipse_70%_60%_at_20%_10%,#000_20%,transparent_75%)]"
          />
          <Wrap className="relative grid grid-cols-1 gap-14 pb-20 pt-14 sm:pt-20 lg:grid-cols-12 lg:gap-12 lg:pb-28 lg:pt-24">
            <div className="min-w-0 lg:col-span-6 lg:pt-4">
              <p className="flex flex-wrap items-center gap-3 font-mono text-[11px] uppercase tracking-[0.2em] text-ash">
                <span className="inline-flex items-center gap-2 rounded-sm border border-verified/35 bg-verified/10 px-2 py-1 text-verified">
                  <span className="h-1.5 w-1.5 rounded-full bg-verified" />v{VERSION}
                </span>
                <span>GOAT spelled backwards</span>
              </p>

              <h1 className="mt-7 text-balance text-[2.5rem] font-semibold leading-[0.98] tracking-[-0.04em] text-bone sm:text-6xl lg:text-[3.6rem] xl:text-[4rem]">
                One index for every disk you own.
                <span className="mt-3 block text-[0.7em] leading-[1.06] tracking-[-0.03em] text-ash">Searched, deduplicated, and quietly healed.</span>
              </h1>

              <p className="mt-7 max-w-xl text-pretty text-[17px] leading-relaxed text-ash">
                Taog walks your hosts and NAS shares into a single SQLite WAL + FTS5 index — then
                searches inside files, collapses duplicates all the way up to cloned folders, and
                restores silently rotted files from byte-verified copies.{" "}
                <span className="text-bone">Your mounts stay read-only until you say otherwise.</span>
              </p>

              {/* Quickstart terminal */}
              <div className="mt-9 max-w-xl overflow-hidden rounded-md border border-line bg-ink">
                <div className="flex items-center justify-between gap-3 border-b border-line bg-panel px-3 py-1.5">
                  <span className="font-mono text-[10.5px] uppercase tracking-[0.18em] text-ash">
                    Quickstart · Docker Compose
                  </span>
                  <CopyButton text={QUICKSTART} />
                </div>
                <pre className="overflow-x-auto px-4 py-4 font-mono text-[13px] leading-[1.75] text-bone">
                  <code>
                    <span className="select-none text-signal">$ </span>git clone https://github.com/jerrytunin/taog.git
                    {"\n"}
                    <span className="select-none text-ash">{"  "}</span>&amp;&amp; cd taog
                    {"\n"}
                    <span className="select-none text-ash">{"  "}</span>&amp;&amp; docker compose up -d
                  </code>
                </pre>
                <dl className="grid gap-1 border-t border-line px-4 py-3 font-mono text-[11.5px] sm:grid-cols-[5rem_1fr]">
                  <dt className="text-verified">studio</dt>
                  <dd className="text-ash">http://localhost:8116</dd>
                  <dt className="text-verified">api</dt>
                  <dd className="text-ash">http://localhost:8115/api/v1/health</dd>
                  <dt className="text-verified">mcp</dt>
                  <dd className="text-ash">POST http://localhost:8115/mcp</dd>
                </dl>
              </div>

              <div className="mt-8 flex flex-wrap items-center gap-3">
                <Link
                  href="/docs/"
                  className="inline-flex h-11 items-center gap-2 rounded bg-signal px-5 font-mono text-[12px] font-semibold uppercase tracking-[0.14em] text-ink transition-colors hover:bg-bone"
                >
                  Read the docs <span aria-hidden="true">→</span>
                </Link>
                <a
                  href={REPO_URL}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex h-11 items-center gap-2.5 rounded border border-line bg-panel px-5 font-mono text-[12px] uppercase tracking-[0.14em] text-bone transition-colors hover:border-signal/60 hover:text-signal"
                >
                  <GitHubIcon className="h-4 w-4" />
                  jerrytunin/taog
                </a>
              </div>
            </div>

            <div className="min-w-0 lg:col-span-6">
              <TelemetryPanel />
              <p className="mt-3 font-mono text-[10.5px] leading-relaxed text-ash">
                Illustrative telemetry rendered from sample data. Live events stream from{" "}
                <span className="text-bone">GET /api/v1/events</span>.
              </p>
            </div>
          </Wrap>

          {/* Nameplate */}
          <div className="relative border-t border-line bg-panel">
            <Wrap>
              <dl className="-mx-4 grid grid-cols-2 gap-px bg-line sm:grid-cols-3 lg:grid-cols-6">
                {NAMEPLATE.map((item) => (
                  <div key={item.k} className="bg-panel px-4 py-4">
                    <dt className="font-mono text-[10px] uppercase tracking-[0.2em] text-ash">{item.k}</dt>
                    <dd className="mt-1 font-mono text-[12.5px] text-bone">{item.v}</dd>
                  </div>
                ))}
              </dl>
            </Wrap>
          </div>
        </section>

        {/* ── Architecture ─────────────────────────────────────────────── */}
        <section id="architecture" className="border-b border-line py-24 lg:py-32">
          <Wrap>
            <SectionHeader index="01" kicker="Architecture" title="Ten subsystems. One SQLite file.">
              Every engine reads from and writes to the same WAL-mode database. A file the walker
              discovers is immediately searchable, hashable, comparable, and healable — without a
              second crawler, a second index, or a second copy of your metadata.
            </SectionHeader>

            {/* Signal path */}
            <div className="mt-16 grid grid-cols-1 lg:grid-cols-12 lg:gap-8">
             <div className="lg:col-span-9 lg:col-start-4">
              <ol className="grid grid-cols-1 gap-px overflow-hidden rounded-t-lg border border-line bg-line sm:grid-cols-2 xl:grid-cols-4">
                {STAGES.map((stage, i) => (
                  <li key={stage.code} className="relative bg-panel p-5">
                    <p className="flex items-baseline justify-between font-mono text-[10.5px] uppercase tracking-[0.2em]">
                      <span className="text-signal">
                        {stage.code} — {stage.name}
                      </span>
                      {i < STAGES.length - 1 && (
                        <span aria-hidden="true" className="hidden text-ash xl:inline">
                          →
                        </span>
                      )}
                    </p>
                    <p className="mt-1.5 text-sm text-ash">{stage.caption}</p>
                    <ul className="mt-5 space-y-2">
                      {stage.items.map(([code, label]) => (
                        <li key={label} className="flex items-baseline gap-3 font-mono text-[12px]">
                          <span className="text-ash/70">{code}</span>
                          <span className="text-bone">{label}</span>
                        </li>
                      ))}
                    </ul>
                  </li>
                ))}
              </ol>
              <div className="flex flex-col gap-3 rounded-b-lg border border-t-0 border-line bg-ink px-5 py-4 sm:flex-row sm:items-center sm:gap-6">
                <p className="flex shrink-0 items-center gap-3 font-mono text-[12px]">
                  <span className="h-2 w-2 rounded-[1px] bg-signal" aria-hidden="true" />
                  <span className="text-bone">taog.db</span>
                  <span className="text-ash">WAL · FTS5</span>
                </p>
                <p className="flex flex-wrap gap-x-3 gap-y-1 font-mono text-[11px] text-ash">
                  {TABLES.map((t) => (
                    <span key={t}>{t}</span>
                  ))}
                </p>
              </div>
             </div>
            </div>

            {/* Ledger */}
            <ol className="mt-20 grid grid-cols-1 border-b border-line lg:grid-cols-2 lg:gap-x-16">
              {SUBSYSTEMS.map((s) => (
                <li key={s.code} className="grid grid-cols-[2.75rem_minmax(0,1fr)] border-t border-line py-7">
                  <span className="pt-0.5 font-mono text-[13px] tabular-nums text-signal">{s.code}</span>
                  <div>
                    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
                      <h3 className="text-[17px] font-semibold tracking-[-0.01em] text-bone">{s.name}</h3>
                      <StatusPill status={s.status}>
                        {s.status === "live" ? `Shipped · ${s.milestone}` : `In progress · ${s.milestone}`}
                      </StatusPill>
                    </div>
                    <p className="mt-2.5 text-pretty text-[15px] leading-relaxed text-ash">{s.body}</p>
                    <p className="mt-3 flex items-center gap-2 font-mono text-[11px] text-bone/75">
                      <span aria-hidden="true" className="h-px w-3 bg-signal/70" />
                      {s.spec}
                    </p>
                  </div>
                </li>
              ))}
            </ol>
          </Wrap>
        </section>

        {/* ── Consolidation matrix ─────────────────────────────────────── */}
        <section id="matrix" className="border-b border-line py-24 lg:py-32">
          <Wrap>
            <SectionHeader index="02" kicker="Consolidation" title="Five tools, five crawlers. Or one walk.">
              sist2 searches. Diskover maps. Czkawka and rmlint hunt duplicates. Spacedrive
              browses. Each is excellent at its slice — and each keeps its own scanner, its own
              index, and its own idea of what is on your disks. Taog runs one walk and answers all
              of it from a single Go binary, a single SQLite file, and a single Next.js studio.
            </SectionHeader>

            {/* relative: contains the sr-only (absolute) labels inside the scroll area */}
            <div className="relative mt-16 overflow-x-auto rounded-lg border border-line">
              <table className="w-full min-w-[860px] table-fixed border-separate border-spacing-0 text-left">
                <caption className="sr-only">
                  Capability comparison between Taog, sist2, Diskover, Czkawka, rmlint, and Spacedrive
                </caption>
                <colgroup>
                  <col className="w-[28%]" />
                  {TOOLS.map((tool) => (
                    <col key={tool.name} className="w-[12%]" />
                  ))}
                </colgroup>
                <thead>
                  <tr>
                    <th
                      scope="col"
                      className="sticky left-0 z-10 border-b border-r border-line bg-panel px-5 py-4 align-bottom"
                    >
                      <span className="font-mono text-[10.5px] uppercase tracking-[0.2em] text-ash">
                        Capability
                      </span>
                    </th>
                    {TOOLS.map((tool, i) => (
                      <th
                        key={tool.name}
                        scope="col"
                        className={`border-b border-line px-4 py-4 align-bottom ${
                          i === 0 ? "border-x border-t-2 border-x-signal/25 border-t-signal border-b-line bg-signal/5" : "bg-panel"
                        }`}
                      >
                        <span
                          className={`block text-[15px] font-semibold tracking-[-0.01em] ${
                            i === 0 ? "text-signal" : "text-bone"
                          }`}
                        >
                          {tool.name}
                        </span>
                        <span className="mt-1 block font-mono text-[10px] font-normal leading-snug text-ash">
                          {tool.stack}
                        </span>
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {MATRIX.map((row) => (
                    <tr key={row.capability} className="group">
                      <th
                        scope="row"
                        className="sticky left-0 z-10 border-b border-r border-line bg-ink group-last:border-b-0 px-5 py-3.5 text-[14px] font-normal text-bone"
                      >
                        {row.capability}
                      </th>
                      {row.marks.map((mark, i) => (
                        <td
                          key={TOOLS[i].name}
                          className={`border-b border-line px-4 py-3.5 font-mono group-last:border-b-0 text-[13px] ${
                            i === 0 ? "border-x border-x-signal/25 bg-signal/5" : ""
                          }`}
                        >
                          <MatrixMark mark={mark} primary={i === 0} />
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <div className="mt-5 flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
              <p className="flex flex-wrap gap-x-5 gap-y-1.5 font-mono text-[11px] text-ash">
                <span>
                  <span className="text-bone">●</span> native
                </span>
                <span>◐ partial, plugin, or paid tier</span>
                <span>
                  <span className="text-line">○</span> not offered
                </span>
                <span>
                  <span className="text-signal">◐ T8</span> landing in the Safe Remediation milestone
                </span>
              </p>
              <p className="max-w-md text-[12.5px] leading-relaxed text-ash lg:text-right">
                Based on each project&apos;s public documentation for its free edition. Spotted
                something out of date?{" "}
                <a
                  href={`${REPO_URL}/issues`}
                  target="_blank"
                  rel="noreferrer"
                  className="text-bone underline decoration-line underline-offset-4 hover:decoration-signal"
                >
                  Open an issue
                </a>
                .
              </p>
            </div>
          </Wrap>
        </section>

        {/* ── MCP ──────────────────────────────────────────────────────── */}
        <section id="mcp" className="border-b border-line py-24 lg:py-32">
          <Wrap>
            <SectionHeader index="03" kicker="MCP integration" title="A storage oracle your agents can call.">
              Taog speaks JSON-RPC 2.0 MCP on the same port as its API. Homelab agents can ask
              what is eating the array, how much is reclaimable, or whether anything rotted
              overnight — and get answers from the index instead of kicking off a fresh crawl.
            </SectionHeader>

            <div className="mt-16 grid grid-cols-1 gap-10 lg:grid-cols-12 lg:gap-8">
              <div className="lg:col-span-3">
                <dl className="divide-y divide-line border-y border-line font-mono text-[12px]">
                  {[
                    ["Endpoint", "POST :8115/mcp"],
                    ["Transport", "JSON-RPC 2.0"],
                    ["Protocol", "2024-11-05"],
                    ["Methods", "initialize · tools/list · tools/call"],
                    ["Auth", "Optional TAOG_API_KEY"],
                  ].map(([k, v]) => (
                    <div key={k} className="flex items-baseline justify-between gap-4 py-3">
                      <dt className="text-ash">{k}</dt>
                      <dd className="text-bone">{v}</dd>
                    </div>
                  ))}
                </dl>
                <p className="mt-5 text-sm leading-relaxed text-ash">
                  All five tools are live in both <span className="font-mono text-bone">tools/list</span>{" "}
                  and <span className="font-mono text-bone">tools/call</span> — including weighted FTS5 search,
                  growth deltas, reclaimable summaries, bit-rot status, and SQL storage tiers.
                </p>
                <Link
                  href="/docs/#mcp"
                  className="mt-5 inline-flex items-center gap-2 font-mono text-[12px] uppercase tracking-[0.14em] text-signal hover:text-bone"
                >
                  MCP reference <span aria-hidden="true">→</span>
                </Link>
              </div>
              <div className="min-w-0 lg:col-span-9">
                <McpExplorer />
              </div>
            </div>
          </Wrap>
        </section>

        {/* ── Closing ──────────────────────────────────────────────────── */}
        <section className="relative overflow-hidden">
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 bg-grid [mask-image:radial-gradient(ellipse_60%_80%_at_80%_100%,#000_10%,transparent_70%)]"
          />
          <Wrap className="relative grid grid-cols-1 gap-10 py-24 lg:grid-cols-12 lg:gap-8 lg:py-32">
            <div className="lg:col-span-5">
              <p className="font-mono text-[11px] uppercase tracking-[0.22em] text-signal">§04 — Deploy</p>
              <h2 className="mt-5 text-balance text-3xl font-semibold leading-[1.08] tracking-[-0.028em] text-bone sm:text-4xl lg:text-[2.75rem]">
                Point it at /mnt.
                <span className="block text-ash">It only reads.</span>
              </h2>
              <p className="mt-5 max-w-md text-pretty leading-relaxed text-ash">
                Bind your shares <span className="font-mono text-bone">:ro,rslave</span>, run one
                command, and open the studio on <span className="font-mono text-bone">:8116</span>.
                Nothing is written to your data until a remediation plan you reviewed says so.
              </p>
            </div>
            <div className="min-w-0 lg:col-span-7 lg:pt-10">
              <CodeBlock
                lang="yaml"
                label="docker-compose.yml · taog-backend.volumes"
                code={`volumes:\n  - ./data:/data\n  # Expose host / NAS storage read-only for indexing:\n  - /mnt:/mnt:ro,rslave`}
              />
              <div className="mt-6 flex flex-wrap gap-3">
                <Link
                  href="/docs/#quickstart"
                  className="inline-flex h-11 items-center gap-2 rounded bg-signal px-5 font-mono text-[12px] font-semibold uppercase tracking-[0.14em] text-ink transition-colors hover:bg-bone"
                >
                  Self-hosting guide <span aria-hidden="true">→</span>
                </Link>
                <Link
                  href="/docs/#mounts"
                  className="inline-flex h-11 items-center gap-2 rounded border border-line bg-panel px-5 font-mono text-[12px] uppercase tracking-[0.14em] text-bone transition-colors hover:border-signal/60 hover:text-signal"
                >
                  Mount guide
                </Link>
              </div>
            </div>
          </Wrap>
        </section>
      </main>

      <SiteFooter />
    </>
  );
}
