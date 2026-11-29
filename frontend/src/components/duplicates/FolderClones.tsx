"use client";

import { useEffect, useState } from "react";
import { fetchFolderDedup, formatBytes, type FolderDedupResponse } from "@/lib/api";

function shortHash(hash: string): string {
  return hash.length > 20 ? `${hash.slice(0, 12)}…${hash.slice(-6)}` : hash;
}

function overlapColor(ratio: number): string {
  if (ratio >= 0.99) return "border-[#10b981]/50 bg-[#10b981]/15 text-[#10b981]";
  if (ratio >= 0.8) return "border-[#f59e0b]/50 bg-[#f59e0b]/10 text-[#f59e0b]";
  return "border-[#06b6d4]/50 bg-[#06b6d4]/10 text-[#06b6d4]";
}

export function FolderClones({ reloadKey, sourceName }: { reloadKey: number; sourceName: (id: number) => string }) {
  const [minOverlap, setMinOverlap] = useState(0.95);
  const [query, setQuery] = useState(0.95);
  const [data, setData] = useState<FolderDedupResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Debounce slider drags so the endpoint is not hit on every step.
  useEffect(() => {
    const timer = setTimeout(() => setQuery(minOverlap), 250);
    return () => clearTimeout(timer);
  }, [minOverlap]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    fetchFolderDedup(query)
      .then((result) => {
        if (!cancelled) setData(result);
      })
      .catch((cause: unknown) => {
        if (!cancelled) setError(cause instanceof Error ? cause.message : "Failed to load folder clones");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [query, reloadKey]);

  const exact = data?.exact_clones ?? [];
  const subset = data?.subset_clones ?? [];

  return (
    <div className="space-y-6">
      <section className="flex flex-wrap items-center gap-4 rounded-md border border-[#242927] bg-[#131615] p-4">
        <label htmlFor="overlap-slider" className="font-mono text-xs uppercase tracking-wider text-[#8b948f]">
          Min overlap
        </label>
        <input
          id="overlap-slider"
          type="range"
          min={0.5}
          max={1}
          step={0.05}
          value={minOverlap}
          onChange={(event) => setMinOverlap(Number(event.target.value))}
          className="w-56 accent-[#f59e0b]"
        />
        <span className="w-14 font-mono text-sm tabular-nums text-[#f59e0b]">{minOverlap.toFixed(2)}</span>
        <span className="font-mono text-xs text-[#8b948f]">
          {loading ? "Loading…" : `${exact.length} exact · ${subset.length} subset`}
        </span>
      </section>

      {error && <p role="alert" className="rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-3 text-sm text-[#ef4444]">{error}</p>}

      <section className="space-y-3" aria-labelledby="exact-clones-heading">
        <h2 id="exact-clones-heading" className="font-mono text-xs uppercase tracking-widest text-[#10b981]">
          Exact 100% Cloned Directories
        </h2>
        {exact.length === 0 ? (
          <p className="rounded border border-dashed border-[#242927] p-6 text-center text-sm text-[#8b948f]">
            {loading ? "Loading…" : "No identical directory trees found. Build Merkle folder trees after a scan to detect clones."}
          </p>
        ) : (
          <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
            {exact.map((clone) => (
              <article key={clone.merkle_hash} className="space-y-3 rounded-md border border-[#242927] bg-[#131615] p-4">
                <header className="flex flex-wrap items-center justify-between gap-2 font-mono text-xs">
                  <span title={clone.merkle_hash}>
                    <span className="text-[#8b948f]">merkle:</span>{shortHash(clone.merkle_hash)}
                  </span>
                  <span className="flex gap-3">
                    <span className="text-[#f59e0b]">{formatBytes(clone.total_bytes)}</span>
                    <span className="text-[#8b948f]">{clone.file_count.toLocaleString()} files</span>
                    <span className="text-[#06b6d4]">{clone.members.length} copies</span>
                  </span>
                </header>
                <ul className="space-y-1">
                  {clone.members.map((member) => (
                    <li key={`${member.source_id}:${member.dir_path}`} className="flex items-center gap-2 rounded bg-[#0b0d0c] px-2 py-1.5">
                      <span className="shrink-0 rounded bg-[#242927] px-1.5 py-0.5 font-mono text-[10px] text-[#8b948f]">{sourceName(member.source_id)}</span>
                      <span className="break-all font-mono text-xs">{member.dir_path}</span>
                    </li>
                  ))}
                </ul>
              </article>
            ))}
          </div>
        )}
      </section>

      <section className="space-y-3" aria-labelledby="subset-clones-heading">
        <h2 id="subset-clones-heading" className="font-mono text-xs uppercase tracking-widest text-[#06b6d4]">
          Subset Cloned Directories
        </h2>
        {subset.length === 0 ? (
          <p className="rounded border border-dashed border-[#242927] p-6 text-center text-sm text-[#8b948f]">
            {loading ? "Loading…" : `No directory pairs overlap by at least ${(minOverlap * 100).toFixed(0)}%.`}
          </p>
        ) : (
          <div className="overflow-x-auto rounded border border-[#242927]">
            <table className="w-full text-left text-sm">
              <thead className="bg-[#131615] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                <tr>
                  <th scope="col" className="p-2">Primary</th>
                  <th scope="col" className="p-2">Matched</th>
                  <th scope="col" className="p-2 text-right">Overlap</th>
                  <th scope="col" className="p-2 text-right">Shared</th>
                  <th scope="col" className="p-2 text-right">Total</th>
                  <th scope="col" className="p-2 text-right">Shared files</th>
                </tr>
              </thead>
              <tbody>
                {subset.map((pair) => (
                  <tr
                    key={`${pair.primary_source_id}:${pair.primary_dir}|${pair.matched_source_id}:${pair.matched_dir}`}
                    className="border-t border-[#242927] align-top hover:bg-[#242927]/40"
                  >
                    <td className="p-2">
                      <span className="mr-1 rounded bg-[#242927] px-1.5 py-0.5 font-mono text-[10px] text-[#8b948f]">{sourceName(pair.primary_source_id)}</span>
                      <span className="break-all font-mono text-xs">{pair.primary_dir}</span>
                    </td>
                    <td className="p-2">
                      <span className="mr-1 rounded bg-[#242927] px-1.5 py-0.5 font-mono text-[10px] text-[#8b948f]">{sourceName(pair.matched_source_id)}</span>
                      <span className="break-all font-mono text-xs">{pair.matched_dir}</span>
                    </td>
                    <td className="p-2 text-right">
                      <span className={`rounded border px-2 py-0.5 font-mono text-[11px] font-semibold ${overlapColor(pair.overlap_ratio)}`}>
                        {(pair.overlap_ratio * 100).toFixed(1)}%
                      </span>
                    </td>
                    <td className="whitespace-nowrap p-2 text-right font-mono text-xs tabular-nums text-[#f59e0b]">{formatBytes(pair.shared_bytes)}</td>
                    <td className="whitespace-nowrap p-2 text-right font-mono text-xs tabular-nums text-[#8b948f]">{formatBytes(pair.total_bytes)}</td>
                    <td className="whitespace-nowrap p-2 text-right font-mono text-xs tabular-nums">{pair.shared_files.toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
