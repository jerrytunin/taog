"use client";

import { useEffect, useState } from "react";
import { fetchGrowth, formatBytes, type GrowthDelta } from "@/lib/api";

type GrowthWindow = "24h" | "7d" | "30d";
const windows: GrowthWindow[] = ["24h", "7d", "30d"];
// Growth beyond this is highlighted crimson instead of amber.
const LARGE_GROWTH_BYTES = 1024 ** 3;

function signedBytes(delta: number): string {
  if (delta === 0) return "0 B";
  return `${delta > 0 ? "+" : "−"}${formatBytes(Math.abs(delta))}`;
}

function signedCount(delta: number): string {
  if (delta === 0) return "0";
  return `${delta > 0 ? "+" : "−"}${Math.abs(delta).toLocaleString()}`;
}

function deltaColor(delta: number): { text: string; bar: string } {
  if (delta < 0) return { text: "text-[#10b981]", bar: "bg-[#10b981]" };
  if (delta >= LARGE_GROWTH_BYTES) return { text: "text-[#ef4444]", bar: "bg-[#ef4444]" };
  if (delta > 0) return { text: "text-[#f59e0b]", bar: "bg-[#f59e0b]" };
  return { text: "text-[#8b948f]", bar: "bg-[#8b948f]" };
}

export function GrowthPanel({ sourceId, reloadKey }: { sourceId?: number; reloadKey: number }) {
  const [windowSel, setWindowSel] = useState<GrowthWindow>("24h");
  const [rows, setRows] = useState<GrowthDelta[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    fetchGrowth(windowSel, sourceId)
      .then((result) => {
        if (!cancelled) setRows(result);
      })
      .catch((cause: unknown) => {
        if (!cancelled) setError(cause instanceof Error ? cause.message : "Failed to load growth deltas");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [windowSel, sourceId, reloadKey]);

  const maxMagnitude = rows.reduce((max, row) => Math.max(max, Math.abs(row.delta_bytes)), 0);
  const netBytes = rows.reduce((sum, row) => sum + row.delta_bytes, 0);

  return (
    <section className="space-y-3 rounded-md border border-[#242927] bg-[#131615] p-5" aria-labelledby="growth-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">Snapshot Diff</p>
          <h2 id="growth-heading" className="text-base font-semibold">Growth Delta</h2>
        </div>
        <div role="tablist" aria-label="Growth window" className="flex rounded border border-[#242927] p-0.5 font-mono text-xs">
          {windows.map((option) => (
            <button
              key={option}
              type="button"
              role="tab"
              aria-selected={windowSel === option}
              onClick={() => setWindowSel(option)}
              className={`rounded px-3 py-1 ${windowSel === option ? "bg-[#f59e0b] font-semibold text-[#0b0d0c]" : "text-[#8b948f] hover:text-[#f3f2ed]"}`}
            >
              {option}
            </button>
          ))}
        </div>
      </div>

      {rows.length > 0 && (
        <p className="font-mono text-xs text-[#8b948f]">
          Net change over {windowSel}:{" "}
          <span className={deltaColor(netBytes).text}>{signedBytes(netBytes)}</span> across {rows.length} director{rows.length === 1 ? "y" : "ies"}
        </p>
      )}

      {error ? (
        <p role="alert" className="rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-3 text-sm text-[#ef4444]">{error}</p>
      ) : loading && rows.length === 0 ? (
        <p role="status" className="p-4 text-center font-mono text-xs text-[#8b948f]">Loading growth deltas…</p>
      ) : rows.length === 0 ? (
        <div className="rounded border border-dashed border-[#242927] p-6 text-center text-sm text-[#8b948f]">
          No growth recorded for the {windowSel} window. Capture snapshots at least twice across this window to see per-directory deltas.
        </div>
      ) : (
        <div className={`max-h-96 overflow-auto rounded border border-[#242927] ${loading ? "opacity-60" : ""}`}>
          <table className="w-full text-left text-sm">
            <thead className="sticky top-0 bg-[#131615] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
              <tr>
                <th scope="col" className="p-2">Directory</th>
                <th scope="col" className="p-2 text-right">Δ Bytes</th>
                <th scope="col" className="p-2 text-right">Δ Files</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => {
                const color = deltaColor(row.delta_bytes);
                const width = maxMagnitude > 0 ? (Math.abs(row.delta_bytes) / maxMagnitude) * 100 : 0;
                return (
                  <tr key={row.dir_path} className="border-t border-[#242927] hover:bg-[#242927]/40">
                    <td className="break-all p-2 font-mono text-xs">{row.dir_path}</td>
                    <td className="p-2 text-right">
                      <div className="flex items-center justify-end gap-2">
                        <div className="hidden h-1.5 w-20 overflow-hidden rounded bg-[#242927] sm:block" aria-hidden="true">
                          <div className={`h-full ${color.bar}`} style={{ width: `${width}%` }} />
                        </div>
                        <span className={`whitespace-nowrap font-mono text-xs tabular-nums ${color.text}`}>{signedBytes(row.delta_bytes)}</span>
                      </div>
                    </td>
                    <td className={`whitespace-nowrap p-2 text-right font-mono text-xs tabular-nums ${row.delta_files < 0 ? "text-[#10b981]" : row.delta_files > 0 ? "text-[#f59e0b]" : "text-[#8b948f]"}`}>
                      {signedCount(row.delta_files)}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
