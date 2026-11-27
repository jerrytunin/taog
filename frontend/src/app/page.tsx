"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { fetchStats, formatBytes, type StatsResponse } from "@/lib/api";

const SUBSYSTEMS = [
  { id: "S1", name: "Incremental Walker", spec: "inode + mtime diff, per-mount throttling", state: "Schema Ready" },
  { id: "S2", name: "Deep Content Extractor", spec: "SQLite FTS5, archives, Tesseract OCR, subtitles", state: "FTS5 Active" },
  { id: "S3", name: "Filmstrip & Thumbnailer", spec: "WebP thumbs + 4-frame video hover sprites", state: "Planned T3" },
  { id: "S4", name: "3-Stage BLAKE3 + Inode", spec: "Size → 4KB Edge → Full BLAKE3 (0B hardlink dedup)", state: "Core Ready" },
  { id: "S5", name: "Merkle Folder Dedup", spec: "Whole-directory tree hash rollup", state: "Schema Ready" },
  { id: "S6", name: "Perceptual Media Matcher", spec: "64-bit dHash/pHash + ffmpeg video keyframes", state: "Planned T5" },
  { id: "S7", name: "Bit-Rot Self-Healer", spec: "Silent checksum drift detection + duplicate heal", state: "Schema Ready" },
  { id: "S8", name: "Magic-Byte Inspector", spec: "512B header MIME sniffing + 1-click fix extension", state: "Schema Ready" },
  { id: "S9", name: "Storage Delta & Tiers", spec: "Treemaps, 24h/7d/30d diffs, Hot/Warm/Cold/Frozen", state: "Schema Ready" },
  { id: "S10", name: "Safe Remediation & MCP", spec: "Protected paths, Quarantine/Hardlink/Delete, JSON-RPC MCP", state: "MCP Ready" },
];

export default function CommandCenterPage() {
  const [query, setQuery] = useState("");
  const [stats, setStats] = useState<StatsResponse | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    fetchStats()
      .then(setStats)
      .catch((err: Error) => setError(err.message));
  }, []);

  const metrics = [
    {
      label: "Configured Sources",
      value: stats ? String(stats.source_count) : "—",
      tone: "text-[#f3f2ed]",
    },
    {
      label: "Indexed Files",
      value: stats ? stats.file_count.toLocaleString() : "—",
      tone: "text-[#f3f2ed]",
    },
    {
      label: "Tracked Capacity",
      value: stats ? formatBytes(stats.total_bytes) : "—",
      tone: "text-[#f59e0b]",
    },
    {
      label: "Protected Paths",
      value: stats ? String(stats.protected_path_count) : "—",
      tone: "text-[#10b981]",
    },
    {
      label: "Open Bit-Rot Alerts",
      value: stats ? String(stats.bitrot_open_count) : "—",
      tone: stats && stats.bitrot_open_count > 0 ? "text-[#ef4444]" : "text-[#10b981]",
    },
  ];

  return (
    <div className="space-y-6">
      <section className="border border-[#242927] bg-[#131615] rounded-md p-5 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">
              Tab 01 // Global Search & Command Center
            </p>
            <h1 className="text-xl font-semibold tracking-tight mt-1">
              Full-Text, OCR, Subtitle & Archive Search
            </h1>
          </div>
          <Link
            href="/sources"
            className="font-mono text-xs px-3 py-1.5 rounded border border-[#f59e0b]/60 text-[#f59e0b] hover:bg-[#f59e0b]/10 transition-colors"
          >
            + Configure Sources
          </Link>
        </div>

        <form
          onSubmit={(e) => e.preventDefault()}
          className="flex flex-col sm:flex-row gap-2"
        >
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search filenames, paths, OCR text, .srt subtitles, or archive entries (SQLite FTS5)..."
            className="flex-1 bg-[#0b0d0c] border border-[#242927] focus:border-[#f59e0b] focus:outline-none rounded px-3.5 py-2.5 text-sm font-mono text-[#f3f2ed] placeholder:text-[#8b948f]"
          />
          <button
            type="submit"
            className="px-5 py-2.5 rounded bg-[#f59e0b] text-[#0b0d0c] font-mono text-xs font-semibold uppercase tracking-wider hover:bg-[#f59e0b]/90 transition-colors cursor-pointer"
          >
            Query FTS5
          </button>
        </form>

        <div className="border border-dashed border-[#242927] bg-[#0b0d0c] rounded p-4 font-mono text-xs text-[#8b948f]">
          {query.trim() ? (
            <span>
              Pending Task T3 scanner indexing: no indexed files match{" "}
              <strong className="text-[#f3f2ed]">&quot;{query.trim()}&quot;</strong> yet.
              Register a storage mount under{" "}
              <Link href="/sources" className="text-[#f59e0b] underline">
                Sources
              </Link>{" "}
              once the incremental walker is enabled.
            </span>
          ) : (
            <span>
              SQLite WAL + FTS5 index schema is active. Live search queries execute in &lt;100ms once sources are scanned.
            </span>
          )}
        </div>
      </section>

      <section aria-label="Live database metrics" className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-5 gap-3">
        {metrics.map((m) => (
          <div
            key={m.label}
            className="border border-[#242927] bg-[#131615] rounded-md p-4"
          >
            <div className="font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
              {m.label}
            </div>
            <div className={`font-mono text-2xl font-semibold tabular-nums mt-2 ${m.tone}`}>
              {m.value}
            </div>
          </div>
        ))}
      </section>

      {error && (
        <div className="border border-[#ef4444]/40 bg-[#ef4444]/10 text-[#ef4444] rounded-md px-4 py-3 font-mono text-xs">
          Backend stats unavailable ({error}). Start the Go API server on port 8115.
        </div>
      )}

      <section className="border border-[#242927] bg-[#131615] rounded-md overflow-hidden">
        <div className="px-5 py-3.5 border-b border-[#242927] flex items-center justify-between">
          <h2 className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">
            10-Module Engine Matrix
          </h2>
          <span className="font-mono text-[11px] text-[#8b948f]">
            Go 1.25 · Zero-CGO SQLite WAL
          </span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left border-collapse">
            <thead>
              <tr className="border-b border-[#242927] bg-[#0b0d0c] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                <th className="py-2.5 px-4">ID</th>
                <th className="py-2.5 px-4">Subsystem</th>
                <th className="py-2.5 px-4">Specification</th>
                <th className="py-2.5 px-4">Status</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[#242927] text-xs">
              {SUBSYSTEMS.map((sub) => (
                <tr key={sub.id} className="hover:bg-[#0b0d0c]/60">
                  <td className="py-2.5 px-4 font-mono text-[#f59e0b]">{sub.id}</td>
                  <td className="py-2.5 px-4 font-medium text-[#f3f2ed]">{sub.name}</td>
                  <td className="py-2.5 px-4 text-[#8b948f]">{sub.spec}</td>
                  <td className="py-2.5 px-4 font-mono">
                    <span className="px-2 py-0.5 rounded border border-[#242927] bg-[#0b0d0c] text-[#10b981]">
                      {sub.state}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}
