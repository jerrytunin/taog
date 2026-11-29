"use client";

import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import { RemediationModal } from "@/components/RemediationModal";
import { GrowthPreview } from "@/components/search/GrowthPreview";
import { LiveEventFeed } from "@/components/search/LiveEventFeed";
import { SearchResultRow } from "@/components/search/SearchResultRow";
import {
  fetchStats,
  formatBytes,
  searchFiles,
  type ActionMode,
  type FileRecord,
  type StatsResponse,
} from "@/lib/api";
import { useTaogEvents, type TaogEventEntry } from "@/lib/sse";

const LIMITS = [25, 50, 100] as const;
const MIN_QUERY_LENGTH = 2;
const SAMPLE_QUERIES = ["pdf", "invoice", "IMG*", "\"tax return\"", "srt", "backup"];
const STATS_EVENTS = new Set(["scan_complete", "remediation_complete", "bitrot_healed"]);

const SUBSYSTEMS = [
  { id: "S1", name: "Incremental Walker", spec: "inode + mtime diff, per-mount throttling", state: "Walker Live" },
  { id: "S2", name: "Deep Content Extractor", spec: "SQLite FTS5, archives, Tesseract OCR, subtitles", state: "FTS5 Search Live" },
  { id: "S3", name: "Filmstrip & Thumbnailer", spec: "WebP thumbs + 4-frame video hover sprites", state: "Thumbs Active" },
  { id: "S4", name: "3-Stage BLAKE3 + Inode", spec: "Size → 4KB Edge → Full BLAKE3 (0B hardlink dedup)", state: "Exact Dedup Live" },
  { id: "S5", name: "Merkle Folder Dedup", spec: "Whole-directory tree hash rollup", state: "Clone Finder Live" },
  { id: "S6", name: "Perceptual Media Matcher", spec: "64-bit dHash/pHash + ffmpeg video keyframes", state: "pHash Live" },
  { id: "S7", name: "Bit-Rot Self-Healer", spec: "Silent checksum drift detection + duplicate heal", state: "Scrub + Heal Live" },
  { id: "S8", name: "Magic-Byte Inspector", spec: "512B header MIME sniffing + 1-click fix extension", state: "Inspector Live" },
  { id: "S9", name: "Storage Delta & Tiers", spec: "Treemaps, 24h/7d/30d diffs, Hot/Warm/Cold/Frozen", state: "Analytics Live" },
  { id: "S10", name: "Safe Remediation & MCP", spec: "Protected paths, Quarantine/Hardlink/Delete, JSON-RPC MCP", state: "Guarded REST + MCP" },
];

interface SearchState {
  query: string;
  files: FileRecord[];
  latencyMs: number;
  limit: number;
}

export default function CommandCenterPage() {
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState<number>(50);
  const [searching, setSearching] = useState(false);
  const [result, setResult] = useState<SearchState | null>(null);
  const [searchError, setSearchError] = useState("");
  const [hint, setHint] = useState("");
  const [quarantineTarget, setQuarantineTarget] = useState<FileRecord | null>(null);
  const searchSeq = useRef(0);

  const [stats, setStats] = useState<StatsResponse | null>(null);
  const [statsError, setStatsError] = useState<string | null>(null);
  const [growthKey, setGrowthKey] = useState(0);

  const loadStats = useCallback(() => {
    fetchStats()
      .then((data) => { setStats(data); setStatsError(null); })
      .catch((err: unknown) => setStatsError(err instanceof Error ? err.message : "Failed to load stats"));
  }, []);

  useEffect(() => { loadStats(); }, [loadStats]);

  const onEvent = useCallback((entry: TaogEventEntry) => {
    if (STATS_EVENTS.has(entry.event)) loadStats();
    if (entry.event === "scan_complete") setGrowthKey((key) => key + 1);
  }, [loadStats]);
  const { status, events, clearEvents } = useTaogEvents({ onEvent, maxEntries: 60 });

  const runSearch = useCallback(async (raw: string, searchLimit: number) => {
    const trimmed = raw.trim();
    setSearchError("");
    if (!trimmed) {
      setHint("Enter a filename, path fragment, or extracted-text term to search.");
      return;
    }
    if (trimmed.length < MIN_QUERY_LENGTH) {
      setHint(`Queries need at least ${MIN_QUERY_LENGTH} characters. Use a trailing * for prefix matches (e.g. IMG*).`);
      return;
    }
    setHint("");
    const seq = ++searchSeq.current;
    setSearching(true);
    const started = performance.now();
    try {
      const { files } = await searchFiles(trimmed, searchLimit);
      if (seq !== searchSeq.current) return;
      setResult({ query: trimmed, files, latencyMs: performance.now() - started, limit: searchLimit });
    } catch (err) {
      if (seq !== searchSeq.current) return;
      setSearchError(err instanceof Error ? err.message : "Search request failed");
    } finally {
      if (seq === searchSeq.current) setSearching(false);
    }
  }, []);

  function applySample(sample: string) {
    setQuery(sample);
    void runSearch(sample, limit);
  }

  function clearSearch() {
    searchSeq.current++;
    setQuery("");
    setResult(null);
    setSearchError("");
    setHint("");
    setSearching(false);
  }

  const quarantineModes: ActionMode[] = quarantineTarget?.ext_mismatch ? ["quarantine", "fix_extension"] : ["quarantine"];

  const metrics = [
    { label: "Configured Sources", value: stats ? stats.source_count.toLocaleString() : "—", tone: "text-[#f3f2ed]" },
    { label: "Indexed Files", value: stats ? stats.file_count.toLocaleString() : "—", tone: "text-[#f3f2ed]" },
    { label: "Tracked Capacity", value: stats ? formatBytes(stats.total_bytes) : "—", tone: "text-[#f59e0b]" },
    { label: "Protected Paths", value: stats ? stats.protected_path_count.toLocaleString() : "—", tone: "text-[#10b981]" },
    {
      label: "Open Bit-Rot Alerts",
      value: stats ? stats.bitrot_open_count.toLocaleString() : "—",
      tone: stats && stats.bitrot_open_count > 0 ? "text-[#ef4444]" : "text-[#10b981]",
    },
  ];

  return (
    <div className="space-y-6">
      <section className="space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">
              Tab 01 // Global Search & Command Center
            </p>
            <h1 className="mt-1 text-xl font-semibold tracking-tight">Full-Text, OCR, Subtitle & Archive Search</h1>
          </div>
          <Link href="/sources"
            className="rounded border border-[#f59e0b]/60 px-3 py-1.5 font-mono text-xs text-[#f59e0b] transition-colors hover:bg-[#f59e0b]/10">
            + Configure Sources
          </Link>
        </div>

        <form role="search" onSubmit={(event) => { event.preventDefault(); void runSearch(query, limit); }}
          className="flex flex-col gap-2 sm:flex-row">
          <label htmlFor="fts-query" className="sr-only">Search query</label>
          <input id="fts-query" type="search" value={query} onChange={(event) => setQuery(event.target.value)}
            placeholder="Search filenames, paths, OCR text, .srt subtitles, or archive entries (SQLite FTS5)..."
            className="flex-1 rounded border border-[#242927] bg-[#0b0d0c] px-3.5 py-2.5 font-mono text-sm text-[#f3f2ed] placeholder:text-[#8b948f] focus:border-[#f59e0b] focus:outline-none" />
          <label htmlFor="fts-limit" className="sr-only">Result limit</label>
          <select id="fts-limit" value={limit} onChange={(event) => setLimit(Number(event.target.value))}
            className="rounded border border-[#242927] bg-[#0b0d0c] px-3 py-2.5 font-mono text-xs text-[#f3f2ed] focus:border-[#f59e0b] focus:outline-none">
            {LIMITS.map((value) => <option key={value} value={value}>{value} rows</option>)}
          </select>
          <button type="submit" disabled={searching}
            className="cursor-pointer rounded bg-[#f59e0b] px-5 py-2.5 font-mono text-xs font-semibold uppercase tracking-wider text-[#0b0d0c] transition-colors hover:bg-[#f59e0b]/90 disabled:cursor-wait disabled:opacity-60">
            {searching ? "Querying…" : "Query FTS5"}
          </button>
        </form>

        <div className="flex flex-wrap items-center gap-2 font-mono text-[11px]">
          <span className="uppercase tracking-wider text-[#8b948f]">Try</span>
          {SAMPLE_QUERIES.map((sample) => (
            <button key={sample} type="button" onClick={() => applySample(sample)}
              className={`cursor-pointer rounded-full border px-2.5 py-0.5 transition-colors ${result?.query === sample ? "border-[#f59e0b] text-[#f59e0b]" : "border-[#242927] text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed]"}`}>
              {sample}
            </button>
          ))}
          {(query || result || searchError || hint) && (
            <button type="button" onClick={clearSearch}
              className="cursor-pointer rounded-full border border-[#242927] px-2.5 py-0.5 text-[#8b948f] hover:border-[#ef4444] hover:text-[#ef4444]">
              Clear
            </button>
          )}
        </div>

        {hint && <p role="status" className="rounded border border-[#f59e0b]/30 bg-[#f59e0b]/5 px-3 py-2 font-mono text-xs text-[#f59e0b]">{hint}</p>}
        {searchError && (
          <p role="alert" className="rounded border border-[#ef4444]/40 bg-[#ef4444]/10 px-3 py-2 font-mono text-xs text-[#ef4444]">
            Search failed: {searchError}
          </p>
        )}

        {result ? (
          <div className="overflow-hidden rounded border border-[#242927] bg-[#0b0d0c]/40">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[#242927] px-4 py-2 font-mono text-[11px] text-[#8b948f]">
              <span>
                <span className="text-[#f3f2ed]">{result.files.length.toLocaleString()}</span> match{result.files.length === 1 ? "" : "es"} for{" "}
                <span className="text-[#f59e0b]">&quot;{result.query}&quot;</span>
                {result.files.length >= result.limit && <span> · limit {result.limit} reached</span>}
              </span>
              <span className="tabular-nums">
                roundtrip <span className={result.latencyMs < 100 ? "text-[#10b981]" : "text-[#f59e0b]"}>{result.latencyMs.toFixed(1)} ms</span>
              </span>
            </div>
            {result.files.length === 0 ? (
              <p className="p-6 text-center font-mono text-xs text-[#8b948f]">
                No indexed files match <span className="text-[#f3f2ed]">&quot;{result.query}&quot;</span>. Try a prefix query like{" "}
                <span className="text-[#f3f2ed]">{result.query.replace(/[*"]/g, "")}*</span> or scan more sources.
              </p>
            ) : (
              <ul className="max-h-[36rem] divide-y divide-[#242927] overflow-y-auto">
                {result.files.map((file) => (
                  <SearchResultRow key={file.id} file={file} onQuarantine={setQuarantineTarget} />
                ))}
              </ul>
            )}
          </div>
        ) : !hint && !searchError && (
          <div className="rounded border border-dashed border-[#242927] bg-[#0b0d0c] p-4 font-mono text-xs text-[#8b948f]">
            {searching ? "Querying SQLite FTS5 index…" : (
              <>SQLite WAL + FTS5 index is live. Use quoted phrases (<span className="text-[#f3f2ed]">&quot;tax return&quot;</span>) or prefix stars (<span className="text-[#f3f2ed]">IMG*</span>).</>
            )}
          </div>
        )}
      </section>

      <section aria-label="Live database metrics" className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
        {metrics.map((metric) => (
          <div key={metric.label} className="rounded-md border border-[#242927] bg-[#131615] p-4">
            <div className="font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">{metric.label}</div>
            <div className={`mt-2 font-mono text-2xl font-semibold tabular-nums ${metric.tone}`}>{metric.value}</div>
          </div>
        ))}
      </section>

      {statsError && (
        <div role="alert" className="rounded-md border border-[#ef4444]/40 bg-[#ef4444]/10 px-4 py-3 font-mono text-xs text-[#ef4444]">
          Backend stats unavailable ({statsError}). Start the Go API server on port 8115.
        </div>
      )}

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <GrowthPreview refreshKey={growthKey} />
        <LiveEventFeed status={status} events={events} onClear={clearEvents} />
      </div>

      <section className="overflow-hidden rounded-md border border-[#242927] bg-[#131615]">
        <div className="flex items-center justify-between border-b border-[#242927] px-5 py-3.5">
          <h2 className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">10-Module Engine Matrix</h2>
          <span className="font-mono text-[11px] text-[#8b948f]">Go 1.25 · Zero-CGO SQLite WAL</span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left">
            <thead>
              <tr className="border-b border-[#242927] bg-[#0b0d0c] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                <th scope="col" className="px-4 py-2.5">ID</th>
                <th scope="col" className="px-4 py-2.5">Subsystem</th>
                <th scope="col" className="px-4 py-2.5">Specification</th>
                <th scope="col" className="px-4 py-2.5">Status</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[#242927] text-xs">
              {SUBSYSTEMS.map((sub) => (
                <tr key={sub.id} className="hover:bg-[#0b0d0c]/60">
                  <td className="px-4 py-2.5 font-mono text-[#f59e0b]">{sub.id}</td>
                  <td className="px-4 py-2.5 font-medium text-[#f3f2ed]">{sub.name}</td>
                  <td className="px-4 py-2.5 text-[#8b948f]">{sub.spec}</td>
                  <td className="px-4 py-2.5 font-mono">
                    <span className="inline-flex items-center gap-1.5 whitespace-nowrap rounded border border-[#10b981]/30 bg-[#10b981]/10 px-2 py-0.5 text-[#10b981]">
                      <span className="h-1.5 w-1.5 rounded-full bg-[#10b981]" aria-hidden="true" />
                      {sub.state}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      <RemediationModal
        open={quarantineTarget !== null}
        onClose={() => setQuarantineTarget(null)}
        title={quarantineTarget ? `Quarantine ${quarantineTarget.filename}` : "Quarantine"}
        targets={quarantineTarget ? [quarantineTarget] : []}
        allowedModes={quarantineModes}
        defaultMode="quarantine"
        onCompleted={() => {
          loadStats();
          if (result) void runSearch(result.query, result.limit);
        }}
      />
    </div>
  );
}
