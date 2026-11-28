"use client";

import { useId, useRef, useState, type KeyboardEvent } from "react";
import { StatusPill, type Status } from "./Brand";
import { CopyButton } from "./CopyButton";
import { renderCode } from "@/lib/highlight";

type Tool = {
  name: string;
  status: Status;
  description: string;
  inputSchema: object;
  args: object;
  result: object;
};

/*
 * The three "live" schemas mirror backend/internal/api/server.go (tools/list).
 * T8 schemas and every example result are illustrative and may change.
 */
const TOOLS: Tool[] = [
  {
    name: "taog_search_files",
    status: "live",
    description:
      "Search indexed filenames, paths, OCR text, subtitles, and archive contents via SQLite FTS5.",
    inputSchema: {
      type: "object",
      properties: { query: { type: "string" } },
      required: ["query"],
    },
    args: { query: "lease agreement" },
    result: {
      query: "lease agreement",
      total: 3,
      hits: [
        { path: "/mnt/user/documents/2023/lease-signed.pdf", source: "nas-01", matched: "ocr" },
        { path: "/mnt/user/documents/2021/lease-draft.docx", source: "nas-01", matched: "text" },
        { path: "/mnt/vm/backups/mail-2023-04.zip", source: "docker-vm", matched: "archive" },
      ],
    },
  },
  {
    name: "taog_storage_growth",
    status: "live",
    description:
      "Query 24h, 7d, or 30d directory growth deltas across indexed hosts and NAS shares.",
    inputSchema: {
      type: "object",
      properties: { window: { type: "string", enum: ["24h", "7d", "30d"] } },
    },
    args: { window: "7d" },
    result: {
      window: "7d",
      deltas: [
        { path: "/mnt/user/media/tv", delta_bytes: 41600000000 },
        { path: "/mnt/user/downloads/incomplete", delta_bytes: 12900000000 },
        { path: "/mnt/user/archive/old-vm", delta_bytes: -18400000000 },
      ],
    },
  },
  {
    name: "taog_reclaimable_summary",
    status: "live",
    description:
      "Summarize reclaimable space from exact BLAKE3 duplicates, Merkle folder clones, and perceptual media matches.",
    inputSchema: { type: "object", properties: {} },
    args: {},
    result: {
      reclaimable_bytes: 2140000000000,
      exact_duplicates_bytes: 1310000000000,
      merkle_folder_clones_bytes: 612000000000,
      perceptual_matches_bytes: 218000000000,
      already_hardlinked: { files: 9412, wasted_bytes: 0 },
    },
  },
  {
    name: "taog_bitrot_status",
    status: "t8",
    description:
      "Report open and healed bit-rot events from the BLAKE3 scrubber, including verified donor provenance.",
    inputSchema: {
      type: "object",
      properties: { status: { type: "string", enum: ["open", "healed", "all"] } },
    },
    args: { status: "open" },
    result: {
      open: 1,
      healed_30d: 41,
      events: [
        {
          id: 88,
          path: "/mnt/user/archive/raw/IMG_7781.CR3",
          status: "open",
          size_and_mtime_unchanged: true,
          donor_candidates: 2,
        },
      ],
    },
  },
  {
    name: "taog_storage_tiers",
    status: "t8",
    description:
      "Break capacity into Hot, Warm, Cold, and Frozen tiers by modification age (<30d, <6mo, <2y, older).",
    inputSchema: {
      type: "object",
      properties: { source_id: { type: "integer", description: "Omit for all sources" } },
    },
    args: {},
    result: {
      buckets: [
        { tier: "Hot", bytes: 3480000000000 },
        { tier: "Warm", bytes: 6950000000000 },
        { tier: "Cold", bytes: 11970000000000 },
        { tier: "Frozen", bytes: 16220000000000 },
      ],
    },
  },
];

function Pane({
  label,
  code,
  copy,
  tone,
}: {
  label: string;
  code: string;
  copy?: boolean;
  tone?: string;
}) {
  return (
    <div className="min-w-0">
      <div className="flex items-center justify-between gap-3 border-b border-line px-4 py-2">
        <span className={`font-mono text-[10px] uppercase tracking-[0.18em] ${tone ?? "text-ash"}`}>
          {label}
        </span>
        {copy && <CopyButton text={code} />}
      </div>
      <pre className="overflow-x-auto px-4 py-3 font-mono text-[12px] leading-[1.65] text-bone">
        <code>{renderCode(code, "json")}</code>
      </pre>
    </div>
  );
}

export function McpExplorer() {
  const [active, setActive] = useState(0);
  const tabs = useRef<(HTMLButtonElement | null)[]>([]);
  const baseId = useId();
  const tool = TOOLS[active];

  const request = JSON.stringify(
    {
      jsonrpc: "2.0",
      id: 7,
      method: "tools/call",
      params: { name: tool.name, arguments: tool.args },
    },
    null,
    2,
  );

  function onKeyDown(e: KeyboardEvent<HTMLButtonElement>) {
    const keys: Record<string, number> = {
      ArrowDown: 1,
      ArrowRight: 1,
      ArrowUp: -1,
      ArrowLeft: -1,
    };
    let next: number | null = null;
    if (e.key in keys) next = (active + keys[e.key] + TOOLS.length) % TOOLS.length;
    if (e.key === "Home") next = 0;
    if (e.key === "End") next = TOOLS.length - 1;
    if (next === null) return;
    e.preventDefault();
    setActive(next);
    tabs.current[next]?.focus();
  }

  return (
    <div className="grid grid-cols-1 overflow-hidden rounded-lg border border-line bg-panel lg:grid-cols-[17rem_minmax(0,1fr)]">
      <div
        role="tablist"
        aria-label="Taog MCP tools"
        aria-orientation="vertical"
        className="flex overflow-x-auto border-b border-line lg:flex-col lg:overflow-visible lg:border-b-0 lg:border-r"
      >
        {TOOLS.map((t, i) => {
          const selected = i === active;
          return (
            <button
              key={t.name}
              ref={(el) => {
                tabs.current[i] = el;
              }}
              type="button"
              role="tab"
              id={`${baseId}-tab-${i}`}
              aria-selected={selected}
              aria-controls={`${baseId}-panel`}
              tabIndex={selected ? 0 : -1}
              onClick={() => setActive(i)}
              onKeyDown={onKeyDown}
              className={`group flex shrink-0 items-center justify-between gap-3 border-line px-4 py-3 text-left transition-colors lg:border-b lg:border-l-2 ${
                selected
                  ? "bg-ink lg:border-l-signal"
                  : "hover:bg-ink/50 lg:border-l-transparent"
              }`}
            >
              <span
                className={`font-mono text-[12px] ${selected ? "text-bone" : "text-ash group-hover:text-bone"}`}
              >
                {t.name}
              </span>
              <span
                aria-label={t.status === "live" ? "registered" : "planned for T8"}
                className={`h-1.5 w-1.5 shrink-0 rounded-full ${t.status === "live" ? "bg-verified" : "bg-signal"}`}
              />
            </button>
          );
        })}
        <p className="hidden px-4 py-4 font-mono text-[10.5px] leading-relaxed text-ash lg:block">
          <span className="text-verified">●</span> registered in tools/list today
          <br />
          <span className="text-signal">●</span> lands with the T8 milestone
        </p>
      </div>

      <div
        role="tabpanel"
        id={`${baseId}-panel`}
        aria-labelledby={`${baseId}-tab-${active}`}
        className="min-w-0 bg-ink"
      >
        <div className="border-b border-line px-5 py-4">
          <div className="flex flex-wrap items-center gap-3">
            <h3 className="font-mono text-[15px] text-bone">{tool.name}</h3>
            <StatusPill status={tool.status}>
              {tool.status === "live" ? "Registered" : "T8 · Planned"}
            </StatusPill>
          </div>
          <p className="mt-2 max-w-xl text-sm leading-relaxed text-ash">{tool.description}</p>
        </div>
        <div className="grid grid-cols-1 divide-y divide-line xl:grid-cols-2 xl:divide-x xl:divide-y-0">
          <div className="min-w-0 divide-y divide-line">
            <Pane label="inputSchema" code={JSON.stringify(tool.inputSchema, null, 2)} />
            <Pane label="POST /mcp · request" code={request} copy tone="text-signal" />
          </div>
          <Pane label="result · illustrative" code={JSON.stringify(tool.result, null, 2)} />
        </div>
      </div>
    </div>
  );
}
