"use client";

import { formatBytes, type TierReport } from "@/lib/api";

const tierMeta: Record<string, { label: string; hint: string; bar: string; text: string; border: string }> = {
  Hot: { label: "Hot (<30d)", hint: "Active downloads, configs, recent media", bar: "bg-[#ef4444]", text: "text-[#ef4444]", border: "border-t-[#ef4444]" },
  Warm: { label: "Warm (1-6m)", hint: "Recent builds & working assets", bar: "bg-[#f59e0b]", text: "text-[#f59e0b]", border: "border-t-[#f59e0b]" },
  Cold: { label: "Cold (6m-2y)", hint: "Candidates for archive compression", bar: "bg-[#06b6d4]", text: "text-[#06b6d4]", border: "border-t-[#06b6d4]" },
  Frozen: { label: "Frozen (>2y)", hint: "Long-term archival storage", bar: "bg-[#8b948f]", text: "text-[#8b948f]", border: "border-t-[#8b948f]" },
};
const tierOrder = ["Hot", "Warm", "Cold", "Frozen"];

function share(part: number, whole: number): number {
  return whole > 0 ? (part / whole) * 100 : 0;
}

export function TierPanel({ report, loading, error }: { report: TierReport | null; loading: boolean; error: string | null }) {
  const buckets = tierOrder.map(
    (tier) => report?.buckets.find((bucket) => bucket.tier === tier) ?? { tier, file_count: 0, total_bytes: 0 },
  );
  const totalBytes = report?.total_bytes ?? 0;
  const totalFiles = report?.total_files ?? 0;

  return (
    <section className="space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5" aria-labelledby="tiers-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">Data Tiering</p>
          <h2 id="tiers-heading" className="text-base font-semibold">Hot / Warm / Cold / Frozen Capacity</h2>
        </div>
        <span className="font-mono text-xs text-[#8b948f]">
          {loading ? "Loading tiers…" : `${formatBytes(totalBytes)} · ${totalFiles.toLocaleString()} files`}
        </span>
      </div>

      {error && <p role="alert" className="rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-3 text-sm text-[#ef4444]">{error}</p>}

      <div className="space-y-2.5">
        <div className="space-y-1">
          <div className="flex items-center justify-between font-mono text-[11px] text-[#8b948f]">
            <span className="uppercase tracking-wider">Capacity Share (% Bytes)</span>
            <span className="tabular-nums text-[#f3f2ed]">{formatBytes(totalBytes)}</span>
          </div>
          <div
            className="flex h-5 w-full overflow-hidden rounded border border-[#242927] bg-[#0b0d0c]"
            role="img"
            aria-label={buckets.map((b) => `${tierMeta[b.tier].label} ${share(b.total_bytes, totalBytes).toFixed(1)}% of capacity`).join(", ")}
          >
            {buckets.map((bucket) => {
              const width = share(bucket.total_bytes, totalBytes);
              if (width <= 0) return null;
              return (
                <div
                  key={bucket.tier}
                  className={`${tierMeta[bucket.tier].bar} h-full transition-[width]`}
                  style={{ width: `${width}%` }}
                  title={`${tierMeta[bucket.tier].label}: ${formatBytes(bucket.total_bytes)} (${width.toFixed(1)}% bytes)`}
                />
              );
            })}
          </div>
        </div>

        <div className="space-y-1">
          <div className="flex items-center justify-between font-mono text-[11px] text-[#8b948f]">
            <span className="uppercase tracking-wider">File Count Share (% Files)</span>
            <span className="tabular-nums text-[#f3f2ed]">{totalFiles.toLocaleString()} files</span>
          </div>
          <div
            className="flex h-5 w-full overflow-hidden rounded border border-[#242927] bg-[#0b0d0c]"
            role="img"
            aria-label={buckets.map((b) => `${tierMeta[b.tier].label} ${share(b.file_count, totalFiles).toFixed(1)}% of files`).join(", ")}
          >
            {buckets.map((bucket) => {
              const width = share(bucket.file_count, totalFiles);
              if (width <= 0) return null;
              return (
                <div
                  key={bucket.tier}
                  className={`${tierMeta[bucket.tier].bar} h-full opacity-85 transition-[width]`}
                  style={{ width: `${width}%` }}
                  title={`${tierMeta[bucket.tier].label}: ${bucket.file_count.toLocaleString()} files (${width.toFixed(1)}% count)`}
                />
              );
            })}
          </div>
        </div>
      </div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        {buckets.map((bucket) => {
          const meta = tierMeta[bucket.tier];
          const byteShare = share(bucket.total_bytes, totalBytes);
          const countShare = share(bucket.file_count, totalFiles);
          return (
            <div key={bucket.tier} className={`space-y-2 rounded-md border border-[#242927] border-t-2 ${meta.border} bg-[#0b0d0c] p-4`}>
              <div className="flex items-center justify-between font-mono text-xs">
                <span className={`uppercase tracking-wider ${meta.text}`}>{meta.label}</span>
                <span className="tabular-nums text-[#8b948f]">{byteShare.toFixed(1)}% bytes</span>
              </div>
              <div className="font-mono text-xl font-semibold tabular-nums text-[#f3f2ed]">{formatBytes(bucket.total_bytes)}</div>
              <div className="flex items-center justify-between font-mono text-xs tabular-nums text-[#8b948f]">
                <span>{bucket.file_count.toLocaleString()} files</span>
                <span>{countShare.toFixed(1)}% count</span>
              </div>
              <p className="text-xs text-[#8b948f]">{meta.hint}</p>
            </div>
          );
        })}
      </div>
    </section>
  );
}
