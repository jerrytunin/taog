"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { captureSnapshots, fetchSources, fetchTiers, type SourceItem, type TierReport } from "@/lib/api";
import { GrowthPanel } from "@/components/treemap/GrowthPanel";
import { TierPanel } from "@/components/treemap/TierPanel";
import { TreemapExplorer } from "@/components/treemap/TreemapExplorer";

const controlButton =
  "rounded border border-[#242927] bg-[#0b0d0c] px-3 py-2 text-sm hover:border-[#8b948f] disabled:cursor-not-allowed disabled:opacity-40";

export default function TreemapPage() {
  const [sources, setSources] = useState<SourceItem[]>([]);
  const [sourcesError, setSourcesError] = useState<string | null>(null);
  const [sourceId, setSourceId] = useState<number | undefined>(undefined);
  const [tiers, setTiers] = useState<TierReport | null>(null);
  const [tiersLoading, setTiersLoading] = useState(true);
  const [tiersError, setTiersError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [capturing, setCapturing] = useState(false);
  const [feedback, setFeedback] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  useEffect(() => {
    fetchSources()
      .then((result) => setSources(result.sources))
      .catch((cause: unknown) => setSourcesError(cause instanceof Error ? cause.message : "Failed to load sources"));
  }, []);

  useEffect(() => {
    let cancelled = false;
    setTiersLoading(true);
    setTiersError(null);
    fetchTiers(sourceId)
      .then((report) => {
        if (!cancelled) setTiers(report);
      })
      .catch((cause: unknown) => {
        if (!cancelled) setTiersError(cause instanceof Error ? cause.message : "Failed to load tiers");
      })
      .finally(() => {
        if (!cancelled) setTiersLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sourceId, reloadKey]);

  async function handleCapture() {
    setCapturing(true);
    setFeedback(null);
    try {
      const { snapshots } = await captureSnapshots(sourceId);
      setFeedback({ type: "ok", text: `Captured ${snapshots.toLocaleString()} directory snapshot${snapshots === 1 ? "" : "s"}.` });
      setReloadKey((key) => key + 1);
    } catch (cause) {
      setFeedback({ type: "err", text: cause instanceof Error ? cause.message : "Snapshot capture failed" });
    } finally {
      setCapturing(false);
    }
  }

  const noFiles = !tiersLoading && !tiersError && tiers !== null && tiers.total_files === 0;
  const viewKey = sourceId ?? "all";

  return (
    <div className="space-y-6">
      <section className="rounded-md border border-[#242927] bg-[#131615] p-5">
        <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">Tab 02 // Storage Analytics</p>
        <h1 className="mt-1 text-xl font-semibold tracking-tight">
          Interactive Treemap, 24h/7d/30d Growth Diff & Cold Data Tiering
        </h1>
        <p className="mt-2 text-sm text-[#8b948f]">
          Directory totals roll up from the live file index; growth deltas compare historical directory snapshots.
        </p>
      </section>

      <section className="flex flex-wrap items-end gap-3 rounded-md border border-[#242927] bg-[#131615] p-4" aria-label="Analytics controls">
        <label className="flex flex-col gap-1 text-xs text-[#8b948f]">
          <span className="font-mono uppercase tracking-wider">Source</span>
          <select
            value={sourceId ?? ""}
            onChange={(event) => {
              setSourceId(event.target.value ? Number(event.target.value) : undefined);
              setFeedback(null);
            }}
            className="min-w-48 rounded border border-[#242927] bg-[#0b0d0c] px-3 py-2 text-sm text-[#f3f2ed] focus:border-[#f59e0b] focus:outline-none"
          >
            <option value="">All Sources</option>
            {sources.map((source) => (
              <option key={source.id} value={source.id}>
                {source.name} ({source.host})
              </option>
            ))}
          </select>
        </label>
        <button type="button" onClick={() => void handleCapture()} disabled={capturing} className={`${controlButton} border-[#f59e0b]/60 text-[#f59e0b]`}>
          {capturing ? "Capturing…" : "Capture Snapshot"}
        </button>
        <button type="button" onClick={() => setReloadKey((key) => key + 1)} className={controlButton}>
          Refresh
        </button>
        <div className="min-w-0 flex-1 text-right text-sm" aria-live="polite">
          {feedback && (
            <span role={feedback.type === "err" ? "alert" : "status"} className={feedback.type === "ok" ? "text-[#10b981]" : "text-[#ef4444]"}>
              {feedback.text}
            </span>
          )}
          {sourcesError && <span role="alert" className="text-[#ef4444]">Sources: {sourcesError}</span>}
        </div>
      </section>

      {noFiles ? (
        <section className="space-y-2 rounded-md border border-dashed border-[#242927] bg-[#131615]/50 p-8 text-center">
          <p className="font-mono text-xs uppercase tracking-widest text-[#8b948f]">No Files Indexed Yet</p>
          <p className="mx-auto max-w-xl text-sm text-[#8b948f]">
            Register a source and run a scan from the{" "}
            <Link href="/sources" className="text-[#06b6d4] hover:underline">Sources tab</Link>; the treemap, growth deltas and tiering
            populate as soon as files land in the index.
          </p>
        </section>
      ) : (
        <>
          <TreemapExplorer key={viewKey} sourceId={sourceId} reloadKey={reloadKey} />
          <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
            <GrowthPanel sourceId={sourceId} reloadKey={reloadKey} />
            <TierPanel report={tiers} loading={tiersLoading} error={tiersError} />
          </div>
        </>
      )}
    </div>
  );
}
