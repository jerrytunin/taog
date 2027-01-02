"use client";

import { useEffect, useMemo, useState } from "react";
import { fetchSizeDistribution, formatBytes, type SizeBucket, type SizeDistributionReport } from "@/lib/api";

interface SizeParetoChartProps {
  sourceId?: number;
  reloadKey?: number;
  compact?: boolean;
  onSelectBracket?: (bucket: SizeBucket) => void;
  onInspectFile?: (fileId: number) => void;
  sourceName?: (id: number) => string;
}

const CHART_W = 760;
const CHART_H = 228;
const PAD_L = 42;
const PAD_R = 14;
const PAD_T = 16;
const PAD_B = 46;
const PLOT_W = CHART_W - PAD_L - PAD_R;
const PLOT_H = CHART_H - PAD_T - PAD_B;
const TICKS = [0, 25, 50, 75, 100];

function pct(part: number, whole: number): number {
  return whole > 0 ? (part / whole) * 100 : 0;
}

export function SizeParetoChart({
  sourceId,
  reloadKey = 0,
  compact = false,
  onSelectBracket,
  onInspectFile,
  sourceName,
}: SizeParetoChartProps) {
  const [selectedLabel, setSelectedLabel] = useState<string | null>(null);
  const [report, setReport] = useState<SizeDistributionReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [hoveredIdx, setHoveredIdx] = useState<number | null>(null);

  const activeBucket = useMemo(() => {
    if (!selectedLabel || !report) return null;
    return report.buckets.find((b) => b.label === selectedLabel) ?? null;
  }, [selectedLabel, report]);

  // Reset selected bracket when switching source.
  useEffect(() => {
    setSelectedLabel(null);
  }, [sourceId]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    const minSize = !compact && activeBucket ? activeBucket.min_bytes : undefined;
    const maxSize = !compact && activeBucket && activeBucket.max_bytes !== null ? activeBucket.max_bytes : undefined;
    const topLimit = compact ? 1 : activeBucket ? 20 : 15;
    fetchSizeDistribution({ sourceId, minSize, maxSize, topLimit })
      .then((data) => {
        if (!cancelled) setReport(data);
      })
      .catch((cause: unknown) => {
        if (!cancelled) setError(cause instanceof Error ? cause.message : "Failed to load size distribution");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- intentionally keyed by selectedLabel rather than activeBucket object identity.
  }, [sourceId, reloadKey, compact, selectedLabel]);

  const buckets = useMemo(() => report?.buckets ?? [], [report]);
  const totalFiles = report?.total_files ?? 0;
  const totalBytes = report?.total_bytes ?? 0;

  const insight = useMemo(() => {
    if (buckets.length < 9 || totalFiles === 0) return null;
    const smallFiles = buckets.slice(0, 3).reduce((s, b) => s + b.file_count, 0);
    const smallBytes = buckets.slice(0, 3).reduce((s, b) => s + b.total_bytes, 0);
    const largeFiles = buckets.slice(7, 9).reduce((s, b) => s + b.file_count, 0);
    const largeBytes = buckets.slice(7, 9).reduce((s, b) => s + b.total_bytes, 0);
    return {
      smallFilesPct: pct(smallFiles, totalFiles),
      smallBytesPct: pct(smallBytes, totalBytes),
      largeFilesPct: pct(largeFiles, totalFiles),
      largeBytesPct: pct(largeBytes, totalBytes),
    };
  }, [buckets, totalFiles, totalBytes]);

  const groupW = buckets.length > 0 ? PLOT_W / buckets.length : PLOT_W;
  const barW = Math.min(24, groupW * 0.34);
  const gap = 3;
  const focused = hoveredIdx !== null ? buckets[hoveredIdx] : activeBucket;

  function handleBracketClick(bucket: SizeBucket) {
    if (onSelectBracket) {
      onSelectBracket(bucket);
      return;
    }
    setSelectedLabel((prev) => (prev === bucket.label ? null : bucket.label));
  }

  return (
    <section
      className="space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5"
      aria-labelledby={compact ? "pareto-compact-heading" : "pareto-heading"}
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">Size Pareto</p>
          <h2 id={compact ? "pareto-compact-heading" : "pareto-heading"} className="text-base font-semibold">
            {compact ? "File Count vs. Capacity Distribution" : "Log-Scale File-Size Pareto & Largest Files"}
          </h2>
        </div>
        <div className="flex flex-wrap items-center gap-3 font-mono text-[11px]">
          <span className="inline-flex items-center gap-1.5 text-[#06b6d4]">
            <span className="h-2.5 w-2.5 rounded-sm bg-[#06b6d4]" aria-hidden="true" />
            % Files
          </span>
          <span className="inline-flex items-center gap-1.5 text-[#f59e0b]">
            <span className="h-2.5 w-2.5 rounded-sm bg-[#f59e0b]" aria-hidden="true" />
            % Capacity
          </span>
          {loading && <span role="status" className="text-[#8b948f]">Loading…</span>}
        </div>
      </div>

      {insight && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded border border-[#242927] bg-[#0b0d0c] px-3.5 py-2 font-mono text-xs">
          <span className="text-[#8b948f]">
            <span className="font-semibold text-[#06b6d4]">{insight.smallFilesPct.toFixed(1)}%</span> of files are{" "}
            <span className="text-[#f3f2ed]">&lt; 100 KiB</span> ({insight.smallBytesPct.toFixed(2)}% of capacity)
          </span>
          <span className="text-[#242927]" aria-hidden="true">·</span>
          <span className="text-[#8b948f]">
            <span className="font-semibold text-[#f59e0b]">{insight.largeBytesPct.toFixed(1)}%</span> of capacity is in files{" "}
            <span className="text-[#f3f2ed]">≥ 1 GiB</span> ({insight.largeFilesPct.toFixed(2)}% of files)
          </span>
        </div>
      )}

      {error ? (
        <p role="alert" className="rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-3 text-sm text-[#ef4444]">
          {error}
        </p>
      ) : buckets.length === 0 ? (
        <div className="rounded border border-dashed border-[#242927] p-6 text-center font-mono text-xs text-[#8b948f]">
          {loading ? "Aggregating logarithmic size brackets…" : "No size distribution data available."}
        </div>
      ) : (
        <>
          <div className={`overflow-x-auto rounded border border-[#242927] bg-[#0b0d0c] p-2 ${loading ? "opacity-60" : ""}`}>
            <svg
              viewBox={`0 0 ${CHART_W} ${CHART_H}`}
              className="h-auto w-full min-w-[540px]"
              role="img"
              aria-label="Dual-bar Pareto chart comparing share of files and share of capacity across 9 logarithmic file size brackets"
            >
              {TICKS.map((tick) => {
                const y = PAD_T + PLOT_H - (tick / 100) * PLOT_H;
                return (
                  <g key={tick}>
                    <line
                      x1={PAD_L}
                      y1={y}
                      x2={CHART_W - PAD_R}
                      y2={y}
                      stroke="#242927"
                      strokeDasharray={tick === 0 ? undefined : "3 3"}
                    />
                    <text
                      x={PAD_L - 6}
                      y={y + 3.5}
                      textAnchor="end"
                      fill="#8b948f"
                      fontSize="10"
                      fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                    >
                      {tick}%
                    </text>
                  </g>
                );
              })}

              {buckets.map((bucket, idx) => {
                const filesPct = pct(bucket.file_count, totalFiles);
                const bytesPct = pct(bucket.total_bytes, totalBytes);
                const x0 = PAD_L + idx * groupW;
                const center = x0 + groupW / 2;
                const filesH = Math.max(filesPct > 0 ? 2 : 0, (filesPct / 100) * PLOT_H);
                const bytesH = Math.max(bytesPct > 0 ? 2 : 0, (bytesPct / 100) * PLOT_H);
                const active = selectedLabel === bucket.label || hoveredIdx === idx;
                return (
                  <g
                    key={bucket.label}
                    role="button"
                    tabIndex={0}
                    aria-label={`${bucket.label}: ${bucket.file_count.toLocaleString()} files (${filesPct.toFixed(1)}%), ${formatBytes(bucket.total_bytes)} (${bytesPct.toFixed(1)}%). Click to filter.`}
                    className="cursor-pointer focus:outline-none"
                    onMouseEnter={() => setHoveredIdx(idx)}
                    onMouseLeave={() => setHoveredIdx(null)}
                    onFocus={() => setHoveredIdx(idx)}
                    onBlur={() => setHoveredIdx(null)}
                    onClick={() => handleBracketClick(bucket)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        handleBracketClick(bucket);
                      }
                    }}
                  >
                    <rect
                      x={x0 + 2}
                      y={PAD_T - 4}
                      width={Math.max(4, groupW - 4)}
                      height={PLOT_H + 8}
                      rx="3"
                      fill={active ? "#242927" : "transparent"}
                      fillOpacity={active ? 0.55 : 0}
                      stroke={selectedLabel === bucket.label ? "#f59e0b" : "transparent"}
                      strokeWidth="1"
                    />
                    <rect
                      x={center - barW - gap / 2}
                      y={PAD_T + PLOT_H - filesH}
                      width={barW}
                      height={filesH}
                      rx="2"
                      fill="#06b6d4"
                    />
                    <rect
                      x={center + gap / 2}
                      y={PAD_T + PLOT_H - bytesH}
                      width={barW}
                      height={bytesH}
                      rx="2"
                      fill="#f59e0b"
                    />
                    <text
                      x={center}
                      y={CHART_H - 18}
                      textAnchor="middle"
                      fill={active ? "#f3f2ed" : "#8b948f"}
                      fontSize="9.5"
                      fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                    >
                      {bucket.label}
                    </text>
                  </g>
                );
              })}
            </svg>
          </div>

          <div className="flex min-h-[2.25rem] flex-wrap items-center justify-between gap-2 rounded border border-[#242927] bg-[#0b0d0c]/70 px-3 py-1.5 font-mono text-xs" aria-live="polite">
            {focused ? (
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
                <span className="font-semibold text-[#f3f2ed]">{focused.label}</span>
                <span className="text-[#06b6d4]">
                  {focused.file_count.toLocaleString()} files ({pct(focused.file_count, totalFiles).toFixed(2)}%)
                </span>
                <span className="text-[#f59e0b]">
                  {formatBytes(focused.total_bytes)} ({pct(focused.total_bytes, totalBytes).toFixed(2)}%)
                </span>
              </div>
            ) : (
              <span className="text-[#8b948f]">
                {onSelectBracket
                  ? "Hover to inspect · click any size bracket to browse matching files above"
                  : "Hover to inspect · click any size bracket to inspect its largest files"}
              </span>
            )}
            {!compact && selectedLabel && (
              <button
                type="button"
                onClick={() => setSelectedLabel(null)}
                className="cursor-pointer rounded border border-[#242927] px-2 py-0.5 text-[11px] text-[#f59e0b] hover:border-[#f59e0b]"
              >
                Clear bracket filter
              </button>
            )}
          </div>

          {!compact && report && (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="font-mono text-xs uppercase tracking-wider text-[#8b948f]">
                  {selectedLabel ? `Largest Files in ${selectedLabel}` : "Largest Files in Scope"}
                </h3>
                <span className="font-mono text-[11px] text-[#8b948f]">
                  Showing {report.largest_files.length.toLocaleString()} file{report.largest_files.length === 1 ? "" : "s"}
                </span>
              </div>
              {report.largest_files.length === 0 ? (
                <p className="rounded border border-dashed border-[#242927] p-4 text-center font-mono text-xs text-[#8b948f]">
                  No files in this size bracket.
                </p>
              ) : (
                <div className="max-h-72 overflow-auto rounded border border-[#242927]">
                  <table className="w-full text-left text-xs">
                    <thead className="sticky top-0 bg-[#131615] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                      <tr>
                        <th scope="col" className="p-2">File</th>
                        <th scope="col" className="hidden p-2 sm:table-cell">Source</th>
                        <th scope="col" className="hidden p-2 md:table-cell">Ext</th>
                        <th scope="col" className="p-2 text-right">Size</th>
                      </tr>
                    </thead>
                    <tbody>
                      {report.largest_files.map((file) => (
                        <tr key={file.id} className="border-t border-[#242927] hover:bg-[#242927]/40">
                          <td className="p-2">
                            {onInspectFile ? (
                              <button
                                type="button"
                                onClick={() => onInspectFile(file.id)}
                                className="cursor-pointer break-all text-left font-mono text-[#f3f2ed] hover:text-[#f59e0b] hover:underline"
                              >
                                {file.rel_path}
                              </button>
                            ) : (
                              <span className="break-all font-mono text-[#f3f2ed]">{file.rel_path}</span>
                            )}
                          </td>
                          <td className="hidden whitespace-nowrap p-2 font-mono text-[#8b948f] sm:table-cell">
                            {sourceName ? sourceName(file.source_id) : `src ${file.source_id}`}
                          </td>
                          <td className="hidden whitespace-nowrap p-2 font-mono text-[#8b948f] md:table-cell">
                            {file.ext ? `.${file.ext}` : "—"}
                          </td>
                          <td className="whitespace-nowrap p-2 text-right font-mono tabular-nums text-[#f59e0b]">
                            {formatBytes(file.size_bytes)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          )}
        </>
      )}
    </section>
  );
}
