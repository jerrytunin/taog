"use client";

import { useEffect, useMemo, useState } from "react";
import { fetchFileTypes, formatBytes, searchFiles, type FileRecord, type FileTypeReport } from "@/lib/api";

interface FileTypesPanelProps {
  sourceId?: number;
  reloadKey?: number;
  onInspectFile?: (fileId: number) => void;
  sourceName?: (id: number) => string;
}

const CATEGORY_COLORS: Record<string, string> = {
  Video: "#f59e0b",
  Archives: "#06b6d4",
  Images: "#10b981",
  Audio: "#ef4444",
  Documents: "#f3f2ed",
  "Code/Text": "#fbbf24",
  Other: "#8b948f",
};

const RADIUS = 76;
const CIRCUMFERENCE = 2 * Math.PI * RADIUS;

function pct(part: number, whole: number): number {
  return whole > 0 ? (part / whole) * 100 : 0;
}

export function FileTypesPanel({ sourceId, reloadKey = 0, onInspectFile, sourceName }: FileTypesPanelProps) {
  const [report, setReport] = useState<FileTypeReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [activeCategory, setActiveCategory] = useState<string | null>(null);
  const [selectedExt, setSelectedExt] = useState<string | null>(null);
  const [extFiles, setExtFiles] = useState<FileRecord[] | null>(null);
  const [extLoading, setExtLoading] = useState(false);
  const [extError, setExtError] = useState<string | null>(null);

  useEffect(() => {
    setSelectedExt(null);
    setExtFiles(null);
    setExtError(null);
  }, [sourceId]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    fetchFileTypes(sourceId, 20)
      .then((data) => {
        if (!cancelled) setReport(data);
      })
      .catch((cause: unknown) => {
        if (!cancelled) setError(cause instanceof Error ? cause.message : "Failed to load file-type breakdown");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sourceId, reloadKey]);

  const categories = useMemo(() => report?.categories ?? [], [report]);
  const extensions = useMemo(() => report?.extensions ?? [], [report]);
  const totalBytes = report?.total_bytes ?? 0;
  const totalFiles = report?.total_files ?? 0;
  const maxExtBytes = extensions.reduce((m, item) => Math.max(m, item.total_bytes), 0);

  const slices = useMemo(() => {
    let offset = 0;
    return categories
      .filter((cat) => cat.total_bytes > 0)
      .map((cat) => {
        const frac = totalBytes > 0 ? cat.total_bytes / totalBytes : 0;
        const length = frac * CIRCUMFERENCE;
        const slice = { ...cat, dashArray: `${length} ${CIRCUMFERENCE}`, dashOffset: -offset, pct: frac * 100 };
        offset += length;
        return slice;
      });
  }, [categories, totalBytes]);

  const focusedCategory = useMemo(() => {
    if (!activeCategory) return null;
    return categories.find((c) => c.category === activeCategory) ?? null;
  }, [activeCategory, categories]);

  async function inspectExtension(ext: string) {
    if (ext === "(no ext)") return;
    if (selectedExt === ext) {
      setSelectedExt(null);
      setExtFiles(null);
      setExtError(null);
      return;
    }
    setSelectedExt(ext);
    setExtLoading(true);
    setExtError(null);
    try {
      const res = await searchFiles("", { sourceId, ext, limit: 15 });
      setExtFiles(res.files);
    } catch (cause) {
      setExtError(cause instanceof Error ? cause.message : "Failed to load files for extension");
      setExtFiles([]);
    } finally {
      setExtLoading(false);
    }
  }

  return (
    <section className="space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5" aria-labelledby="filetypes-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">File Composition</p>
          <h2 id="filetypes-heading" className="text-base font-semibold">Storage Categories &amp; Top 20 Extensions</h2>
        </div>
        <span className="font-mono text-xs text-[#8b948f]">
          {loading ? "Loading…" : `${formatBytes(totalBytes)} · ${totalFiles.toLocaleString()} files`}
        </span>
      </div>

      {error ? (
        <p role="alert" className="rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-3 text-sm text-[#ef4444]">
          {error}
        </p>
      ) : loading && !report ? (
        <p role="status" className="rounded border border-dashed border-[#242927] p-6 text-center font-mono text-xs text-[#8b948f]">
          Scanning covering index for categories and extensions…
        </p>
      ) : (
        <div className={`grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,22rem)_1fr] ${loading ? "opacity-60" : ""}`}>
          <div className="space-y-4">
            <div className="relative mx-auto flex w-full max-w-[230px] items-center justify-center">
              <svg
                viewBox="0 0 220 220"
                className="h-56 w-56 -rotate-90"
                role="img"
                aria-label="Storage category share donut chart"
              >
                <circle cx="110" cy="110" r={RADIUS} fill="none" stroke="#242927" strokeWidth="28" />
                {slices.map((slice) => {
                  const color = CATEGORY_COLORS[slice.category] ?? "#8b948f";
                  const highlighted = activeCategory === null || activeCategory === slice.category;
                  return (
                    <circle
                      key={slice.category}
                      cx="110"
                      cy="110"
                      r={RADIUS}
                      fill="none"
                      stroke={color}
                      strokeWidth={activeCategory === slice.category ? 32 : 28}
                      strokeDasharray={slice.dashArray}
                      strokeDashoffset={slice.dashOffset}
                      opacity={highlighted ? 1 : 0.35}
                      className="cursor-pointer transition-all"
                      onMouseEnter={() => setActiveCategory(slice.category)}
                      onMouseLeave={() => setActiveCategory(null)}
                    />
                  );
                })}
              </svg>
              <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center text-center font-mono">
                <span className="text-[10px] uppercase tracking-wider text-[#8b948f]">
                  {focusedCategory ? focusedCategory.category : "Total Capacity"}
                </span>
                <span className="mt-0.5 text-lg font-semibold tabular-nums text-[#f3f2ed]">
                  {formatBytes(focusedCategory ? focusedCategory.total_bytes : totalBytes)}
                </span>
                <span className="text-[11px] tabular-nums text-[#f59e0b]">
                  {focusedCategory
                    ? `${pct(focusedCategory.total_bytes, totalBytes).toFixed(1)}% · ${focusedCategory.file_count.toLocaleString()}`
                    : `${totalFiles.toLocaleString()} files`}
                </span>
              </div>
            </div>

            <ul className="space-y-1.5">
              {categories.map((cat) => {
                const color = CATEGORY_COLORS[cat.category] ?? "#8b948f";
                const active = activeCategory === cat.category;
                return (
                  <li
                    key={cat.category}
                    onMouseEnter={() => setActiveCategory(cat.category)}
                    onMouseLeave={() => setActiveCategory(null)}
                    className={`flex items-center justify-between gap-2 rounded border px-2.5 py-1.5 font-mono text-xs transition-colors ${active ? "border-[#f59e0b]/60 bg-[#0b0d0c]" : "border-[#242927] bg-[#0b0d0c]/50"}`}
                  >
                    <span className="flex items-center gap-2 text-[#f3f2ed]">
                      <span className="h-2.5 w-2.5 shrink-0 rounded-sm" style={{ backgroundColor: color }} aria-hidden="true" />
                      {cat.category}
                    </span>
                    <span className="flex items-center gap-3 tabular-nums">
                      <span className="text-[#8b948f]">{cat.file_count.toLocaleString()}</span>
                      <span className="w-16 text-right text-[#f3f2ed]">{formatBytes(cat.total_bytes)}</span>
                      <span className="w-12 text-right text-[#8b948f]">{pct(cat.total_bytes, totalBytes).toFixed(1)}%</span>
                    </span>
                  </li>
                );
              })}
            </ul>
          </div>

          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="font-mono text-xs uppercase tracking-wider text-[#8b948f]">Top {extensions.length} Extensions by Capacity</h3>
              <span className="font-mono text-[11px] text-[#8b948f]">Click an extension to inspect its largest files</span>
            </div>
            {extensions.length === 0 ? (
              <p className="rounded border border-dashed border-[#242927] p-6 text-center font-mono text-xs text-[#8b948f]">
                No extension breakdown available.
              </p>
            ) : (
              <div className="space-y-1.5">
                {extensions.map((item) => {
                  const color = CATEGORY_COLORS[item.category] ?? "#8b948f";
                  const barPct = maxExtBytes > 0 ? (item.total_bytes / maxExtBytes) * 100 : 0;
                  const clickable = item.ext !== "(no ext)";
                  const isSelected = selectedExt === item.ext;
                  return (
                    <button
                      key={item.ext}
                      type="button"
                      disabled={!clickable}
                      onClick={() => void inspectExtension(item.ext)}
                      className={`grid w-full grid-cols-[6rem_1fr_auto] items-center gap-3 rounded border px-2.5 py-1.5 text-left font-mono text-xs transition-colors ${isSelected ? "border-[#f59e0b] bg-[#0b0d0c]" : "border-[#242927] bg-[#0b0d0c]/40 enabled:cursor-pointer enabled:hover:border-[#8b948f]"} disabled:cursor-default`}
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        <span className="h-2 w-2 shrink-0 rounded-full" style={{ backgroundColor: color }} aria-hidden="true" />
                        <span className="truncate font-semibold text-[#f3f2ed]">
                          {item.ext === "(no ext)" ? item.ext : `.${item.ext}`}
                        </span>
                      </span>
                      <div className="h-2 overflow-hidden rounded bg-[#242927]" aria-hidden="true">
                        <div className="h-full rounded" style={{ width: `${Math.max(barPct > 0 ? 1 : 0, barPct)}%`, backgroundColor: color }} />
                      </div>
                      <span className="flex shrink-0 items-center gap-3 tabular-nums">
                        <span className="w-16 text-right text-[#f3f2ed]">{formatBytes(item.total_bytes)}</span>
                        <span className="hidden w-12 text-right text-[#8b948f] sm:inline">{pct(item.total_bytes, totalBytes).toFixed(1)}%</span>
                        <span className="hidden w-20 text-right text-[#8b948f] md:inline">{item.file_count.toLocaleString()}</span>
                      </span>
                    </button>
                  );
                })}
              </div>
            )}

            {selectedExt && (
              <div className="space-y-2 rounded border border-[#242927] bg-[#0b0d0c] p-3">
                <div className="flex items-center justify-between gap-2 font-mono text-xs">
                  <span className="text-[#f59e0b]">Top 15 .{selectedExt} files</span>
                  <button
                    type="button"
                    onClick={() => {
                      setSelectedExt(null);
                      setExtFiles(null);
                      setExtError(null);
                    }}
                    className="cursor-pointer rounded border border-[#242927] px-2 py-0.5 text-[11px] text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed]"
                  >
                    Close
                  </button>
                </div>
                {extLoading ? (
                  <p role="status" className="font-mono text-xs text-[#8b948f]">Loading largest .{selectedExt} files…</p>
                ) : extError ? (
                  <p role="alert" className="font-mono text-xs text-[#ef4444]">{extError}</p>
                ) : !extFiles || extFiles.length === 0 ? (
                  <p className="font-mono text-xs text-[#8b948f]">No files returned for .{selectedExt}.</p>
                ) : (
                  <div className="max-h-60 overflow-auto rounded border border-[#242927]">
                    <table className="w-full text-left text-xs">
                      <thead className="sticky top-0 bg-[#131615] font-mono text-[10px] uppercase tracking-wider text-[#8b948f]">
                        <tr>
                          <th scope="col" className="p-2">Relative Path</th>
                          <th scope="col" className="hidden p-2 sm:table-cell">Source</th>
                          <th scope="col" className="p-2 text-right">Size</th>
                        </tr>
                      </thead>
                      <tbody>
                        {extFiles.map((file) => (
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
          </div>
        </div>
      )}
    </section>
  );
}
