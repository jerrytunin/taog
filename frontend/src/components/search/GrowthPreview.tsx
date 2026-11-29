"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { fetchGrowth, formatBytes, type GrowthDelta } from "@/lib/api";

const TOP_N = 5;

function signedBytes(delta: number) {
  if (delta === 0) return "0 B";
  return `${delta > 0 ? "+" : "−"}${formatBytes(Math.abs(delta))}`;
}

function signedCount(delta: number) {
  return `${delta > 0 ? "+" : delta < 0 ? "−" : ""}${Math.abs(delta).toLocaleString()} files`;
}

function MoverList({ title, rows, tone }: { title: string; rows: GrowthDelta[]; tone: string }) {
  return (
    <div>
      <h3 className="mb-1.5 font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">{title}</h3>
      {rows.length === 0 ? (
        <p className="font-mono text-xs text-[#8b948f]">None in window.</p>
      ) : (
        <ul className="divide-y divide-[#242927] rounded border border-[#242927]">
          {rows.map((row) => (
            <li key={row.dir_path} className="flex items-center justify-between gap-3 px-3 py-2 font-mono text-xs">
              <span className="min-w-0 truncate text-[#f3f2ed]" title={row.dir_path}>{row.dir_path || "/"}</span>
              <span className="shrink-0 text-right tabular-nums">
                <span className={tone}>{signedBytes(row.delta_bytes)}</span>
                <span className="ml-2 text-[#8b948f]">{signedCount(row.delta_files)}</span>
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** 24h top growing/shrinking directories. Reloads whenever `refreshKey` changes. */
export function GrowthPreview({ refreshKey }: { refreshKey: number }) {
  const [rows, setRows] = useState<GrowthDelta[] | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    fetchGrowth("24h")
      .then((data) => { if (active) { setRows(data); setError(""); } })
      .catch((cause) => { if (active) setError(cause instanceof Error ? cause.message : "Failed to load growth"); });
    return () => { active = false; };
  }, [refreshKey]);

  const growing = (rows ?? []).filter((row) => row.delta_bytes > 0)
    .sort((a, b) => b.delta_bytes - a.delta_bytes).slice(0, TOP_N);
  const shrinking = (rows ?? []).filter((row) => row.delta_bytes < 0)
    .sort((a, b) => a.delta_bytes - b.delta_bytes).slice(0, TOP_N);

  return (
    <section aria-label="24h growth delta" className="flex flex-col overflow-hidden rounded-md border border-[#242927] bg-[#131615]">
      <div className="flex items-center justify-between border-b border-[#242927] px-5 py-3.5">
        <h2 className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">24h Top Movers</h2>
        <Link href="/treemap" className="font-mono text-[11px] text-[#f59e0b] hover:underline">Open Treemap →</Link>
      </div>
      <div className="space-y-4 p-5">
        {error ? (
          <p role="alert" className="font-mono text-xs text-[#ef4444]">Growth deltas unavailable ({error}).</p>
        ) : rows === null ? (
          <p role="status" className="font-mono text-xs text-[#8b948f]">Loading growth deltas…</p>
        ) : rows.length === 0 ? (
          <p className="font-mono text-xs text-[#8b948f]">
            No 24h snapshot deltas yet. Capture snapshots from the <Link href="/treemap" className="text-[#f59e0b] underline">Treemap</Link> tab after scans.
          </p>
        ) : (
          <>
            <MoverList title="Growing" rows={growing} tone="text-[#f59e0b]" />
            <MoverList title="Shrinking" rows={shrinking} tone="text-[#10b981]" />
          </>
        )}
      </div>
    </section>
  );
}
