"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  cancelJob,
  fetchExactDedup,
  fetchSources,
  formatBytes,
  startEngineJob,
  type ExactGroup,
  type ExactReport,
  type FileRecord,
  type JobRecord,
  type SourceItem,
} from "@/lib/api";
import { useTaogEvents } from "@/lib/sse";
import { RemediationModal } from "@/components/RemediationModal";
import { ExactGroupCard } from "@/components/duplicates/ExactGroupCard";
import { FolderClones } from "@/components/duplicates/FolderClones";
import { PipelineTelemetry } from "@/components/duplicates/PipelineTelemetry";
import { applyRule, keepRules, resolveSelection, type GroupSelection, type KeepRule } from "@/components/duplicates/keepRules";

type SubTab = "exact" | "folders";
type GroupFilter = "all" | "reclaimable";

interface QueueItem {
  hash: string;
  keepFile: FileRecord;
  targets: FileRecord[];
}

const PAGE_SIZE = 50;
const controlButton =
  "rounded border border-[#242927] bg-[#0b0d0c] px-3 py-2 text-sm hover:border-[#8b948f] disabled:cursor-not-allowed disabled:opacity-40";

const stageHints = [
  { stage: "Stage 1", title: "Byte Size Grouping", detail: "Zero disk reads for unique sizes; filters most files instantly." },
  { stage: "Stage 2", title: "4 KB Edge BLAKE3", detail: "Reads first 2 KB + last 2 KB only for identical-size candidates." },
  { stage: "Stage 3", title: "Full Streaming BLAKE3", detail: "256-bit verification plus (device_id, inode) hardlink detection." },
];

function shortHash(hash: string): string {
  return hash.length > 16 ? `${hash.slice(0, 12)}…` : hash;
}

export default function DuplicatesPage() {
  const [sources, setSources] = useState<SourceItem[]>([]);
  const [sourceId, setSourceId] = useState<number | undefined>(undefined);
  const [subTab, setSubTab] = useState<SubTab>("exact");
  const [filter, setFilter] = useState<GroupFilter>("all");

  const [groups, setGroups] = useState<ExactGroup[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [telemetry, setTelemetry] = useState<ExactReport | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [folderReloadKey, setFolderReloadKey] = useState(0);
  const [busy, setBusy] = useState<"exact" | "folders" | null>(null);
  const [feedback, setFeedback] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  const [selections, setSelections] = useState<Record<string, GroupSelection>>({});
  const [visibleCount, setVisibleCount] = useState(PAGE_SIZE);

  const [queue, setQueue] = useState<QueueItem[]>([]);
  const [queueTotal, setQueueTotal] = useState(0);
  const completedCurrent = useRef(false);

  const reload = useCallback(() => setReloadKey((key) => key + 1), []);

  const { activeJobs } = useTaogEvents({
    maxEntries: 0,
    onEvent: (entry) => {
      if (entry.event === "remediation_complete") reload();
      if (entry.event === "job_complete" && entry.payload && typeof entry.payload === "object" && "kind" in entry.payload) {
        const job = entry.payload as JobRecord;
        if (job.kind === "dedup_exact") {
          setBusy((prev) => (prev === "exact" ? null : prev));
          if (job.status === "completed") {
            const rep = job.result as ExactReport | undefined;
            if (rep && Array.isArray(rep.groups)) {
              setTelemetry(rep);
              setGroups(rep.groups);
            } else {
              reload();
            }
            setSubTab("exact");
            setFeedback({ type: "ok", text: `Exact scan complete${job.message ? `: ${job.message}` : "."}` });
          } else {
            setFeedback({ type: "err", text: job.status === "cancelled" ? "Exact BLAKE3 scan cancelled." : (job.error || "Exact BLAKE3 scan failed") });
          }
        } else if (job.kind === "dedup_folders") {
          setBusy((prev) => (prev === "folders" ? null : prev));
          if (job.status === "completed") {
            setFolderReloadKey((key) => key + 1);
            setSubTab("folders");
            setFeedback({ type: "ok", text: `Merkle folder build complete${job.message ? `: ${job.message}` : "."}` });
          } else {
            setFeedback({ type: "err", text: job.status === "cancelled" ? "Merkle folder build cancelled." : (job.error || "Merkle folder build failed") });
          }
        }
      }
    },
  });

  const runningExact = Object.values(activeJobs).find((j) => j.kind === "dedup_exact");
  const runningFolders = Object.values(activeJobs).find((j) => j.kind === "dedup_folders");

  useEffect(() => {
    fetchSources()
      .then((result) => setSources(result.sources))
      .catch(() => setSources([]));
  }, []);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    fetchExactDedup(sourceId)
      .then((result) => {
        if (!cancelled) setGroups(result.details);
      })
      .catch((cause: unknown) => {
        if (!cancelled) setError(cause instanceof Error ? cause.message : "Failed to load duplicate groups");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sourceId, reloadKey]);

  const sourceNames = useMemo(() => new Map(sources.map((source) => [source.id, source.name])), [sources]);
  const sourceName = useCallback((id: number) => sourceNames.get(id) ?? `source ${id}`, [sourceNames]);

  const filtered = useMemo(
    () => (filter === "reclaimable" ? groups.filter((group) => !group.already_hardlinked) : groups),
    [groups, filter],
  );
  const resolved = useMemo(() => {
    const map = new Map<string, GroupSelection | undefined>();
    for (const group of groups) map.set(group.blake3_hash, resolveSelection(group, selections[group.blake3_hash]));
    return map;
  }, [groups, selections]);

  const checkedItems = useMemo(() => {
    const items: QueueItem[] = [];
    for (const group of filtered) {
      const selection = resolved.get(group.blake3_hash);
      const files = group.files ?? [];
      const keepFile = files.find((file) => file.id === selection?.keepId);
      const targetIds = new Set(selection?.targetIds ?? []);
      const targets = files.filter((file) => targetIds.has(file.id));
      if (keepFile && targets.length > 0) items.push({ hash: group.blake3_hash, keepFile, targets });
    }
    return items;
  }, [filtered, resolved]);
  const checkedTargetCount = checkedItems.reduce((sum, item) => sum + item.targets.length, 0);

  const totalWasted = groups.reduce((sum, group) => sum + (group.already_hardlinked ? 0 : group.wasted_bytes), 0);
  const hardlinkedCount = groups.filter((group) => group.already_hardlinked).length;

  function changeSource(next: number | undefined) {
    setSourceId(next);
    setTelemetry(null);
    setSelections({});
    setVisibleCount(PAGE_SIZE);
    setFeedback(null);
  }

  function setSelection(hash: string, selection: GroupSelection) {
    setSelections((previous) => ({ ...previous, [hash]: selection }));
  }

  function applyRuleTo(targetGroups: ExactGroup[], rule: KeepRule) {
    setSelections((previous) => {
      const next = { ...previous };
      for (const group of targetGroups) {
        const selection = applyRule(group, rule);
        if (selection) next[group.blake3_hash] = selection;
      }
      return next;
    });
  }

  function openQueue(items: QueueItem[]) {
    if (items.length === 0) return;
    completedCurrent.current = false;
    setQueue(items);
    setQueueTotal(items.length);
  }

  function closeModal() {
    if (completedCurrent.current && queue.length > 1) {
      completedCurrent.current = false;
      setQueue((previous) => previous.slice(1));
    } else {
      completedCurrent.current = false;
      setQueue([]);
      setQueueTotal(0);
    }
  }

  async function handleExactScan() {
    setBusy("exact");
    setFeedback(null);
    try {
      await startEngineJob("/dedup/exact/run", sourceId);
      setFeedback({ type: "ok", text: "Exact BLAKE3 scan started in background — progress updates live over SSE." });
    } catch (cause) {
      setBusy(null);
      setFeedback({ type: "err", text: cause instanceof Error ? cause.message : "Exact BLAKE3 scan failed" });
    }
  }

  async function handleFolderBuild() {
    setBusy("folders");
    setFeedback(null);
    try {
      await startEngineJob("/dedup/folders/run", sourceId);
      setFeedback({ type: "ok", text: "Merkle folder build started in background — progress updates live over SSE." });
    } catch (cause) {
      setBusy(null);
      setFeedback({ type: "err", text: cause instanceof Error ? cause.message : "Merkle folder build failed" });
    }
  }

  const current = queue[0];
  const modalTitle = current
    ? `Remediate group ${shortHash(current.hash)}${queueTotal > 1 ? ` (${queueTotal - queue.length + 1} of ${queueTotal})` : ""}`
    : "";

  return (
    <div className="space-y-6">
      <section className="rounded-md border border-[#242927] bg-[#131615] p-5">
        <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">Tab 03 // Exact & Merkle Deduplication</p>
        <h1 className="mt-1 text-xl font-semibold tracking-tight">
          Exact BLAKE3 Duplicates, Whole-Folder Clones & Hardlink Inspector
        </h1>
        <p className="mt-2 text-sm text-[#8b948f]">
          Distinguishes true wasted space from same-inode hardlinks (reporting{" "}
          <span className="font-mono text-[#10b981]">0 B Wasted</span>) and rolls up identical directory trees via{" "}
          <span className="font-mono text-[#f3f2ed]">dir_merkle</span>. Every remediation runs a dry-run preview first and honours
          protected paths.
        </p>
      </section>

      <section className="flex flex-wrap items-end gap-3 rounded-md border border-[#242927] bg-[#131615] p-4" aria-label="Deduplication controls">
        <label className="flex flex-col gap-1 text-xs text-[#8b948f]">
          <span className="font-mono uppercase tracking-wider">Source</span>
          <select
            value={sourceId ?? ""}
            onChange={(event) => changeSource(event.target.value ? Number(event.target.value) : undefined)}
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
        {runningExact ? (
          <button
            type="button"
            onClick={() => void cancelJob(runningExact.id).catch(() => {})}
            className={`${controlButton} border-[#ef4444]/60 text-[#ef4444]`}
          >
            Cancel Exact Scan
          </button>
        ) : (
          <button
            type="button"
            onClick={() => void handleExactScan()}
            disabled={busy !== null || !!runningFolders}
            className={`${controlButton} border-[#f59e0b]/60 text-[#f59e0b]`}
          >
            {busy === "exact" ? "Starting…" : "Run Exact BLAKE3 Scan"}
          </button>
        )}
        {runningFolders ? (
          <button
            type="button"
            onClick={() => void cancelJob(runningFolders.id).catch(() => {})}
            className={`${controlButton} border-[#ef4444]/60 text-[#ef4444]`}
          >
            Cancel Merkle Build
          </button>
        ) : (
          <button
            type="button"
            onClick={() => void handleFolderBuild()}
            disabled={busy !== null || !!runningExact}
            className={`${controlButton} border-[#06b6d4]/60 text-[#06b6d4]`}
          >
            {busy === "folders" ? "Starting…" : "Build Merkle Folder Trees"}
          </button>
        )}
        <div className="min-w-0 flex-1 text-right text-sm" aria-live="polite">
          {feedback && (
            <span role={feedback.type === "err" ? "alert" : "status"} className={feedback.type === "ok" ? "text-[#10b981]" : "text-[#ef4444]"}>
              {feedback.text}
            </span>
          )}
        </div>
      </section>

      {telemetry ? (
        <PipelineTelemetry report={telemetry} />
      ) : (
        <section className="grid grid-cols-1 gap-3 md:grid-cols-3">
          {stageHints.map((hint) => (
            <div key={hint.stage} className="space-y-1.5 rounded-md border border-[#242927] bg-[#131615] p-4">
              <div className="font-mono text-[11px] uppercase tracking-wider text-[#f59e0b]">{hint.stage}</div>
              <div className="text-sm font-semibold text-[#f3f2ed]">{hint.title}</div>
              <p className="text-xs text-[#8b948f]">{hint.detail}</p>
            </div>
          ))}
        </section>
      )}

      <div role="tablist" aria-label="Duplicate views" className="flex gap-1 border-b border-[#242927]">
        {([
          { id: "exact", label: "Exact File Groups" },
          { id: "folders", label: "Merkle Folder Clones" },
        ] as const).map((tab) => (
          <button
            key={tab.id}
            type="button"
            role="tab"
            aria-selected={subTab === tab.id}
            onClick={() => setSubTab(tab.id)}
            className={`-mb-px border-b-2 px-4 py-2 font-mono text-xs uppercase tracking-wider ${subTab === tab.id ? "border-[#f59e0b] text-[#f3f2ed]" : "border-transparent text-[#8b948f] hover:text-[#f3f2ed]"}`}
          >
            {tab.label}
          </button>
        ))}
      </div>

      {subTab === "exact" ? (
        <div className="space-y-4" role="tabpanel" aria-label="Exact File Groups">
          <section className="flex flex-wrap items-center gap-3 rounded-md border border-[#242927] bg-[#131615] p-3">
            <div className="flex rounded border border-[#242927] p-0.5 font-mono text-xs" role="group" aria-label="Group filter">
              {([
                { id: "all", label: "Show All" },
                { id: "reclaimable", label: "Reclaimable Only" },
              ] as const).map((option) => (
                <button
                  key={option.id}
                  type="button"
                  aria-pressed={filter === option.id}
                  onClick={() => {
                    setFilter(option.id);
                    setVisibleCount(PAGE_SIZE);
                  }}
                  className={`rounded px-3 py-1 ${filter === option.id ? "bg-[#f59e0b] font-semibold text-[#0b0d0c]" : "text-[#8b948f] hover:text-[#f3f2ed]"}`}
                >
                  {option.label}
                </button>
              ))}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">Apply to all</span>
              {keepRules.map(({ rule, label }) => (
                <button
                  key={rule}
                  type="button"
                  disabled={filtered.length === 0}
                  onClick={() => applyRuleTo(filtered, rule)}
                  className="rounded border border-[#242927] px-2 py-1 font-mono text-[11px] hover:border-[#06b6d4] hover:text-[#06b6d4] disabled:opacity-40"
                >
                  {label}
                </button>
              ))}
              <button
                type="button"
                disabled={checkedTargetCount === 0}
                onClick={() => setSelections({})}
                className="rounded border border-[#242927] px-2 py-1 font-mono text-[11px] text-[#8b948f] hover:border-[#8b948f] disabled:opacity-40"
              >
                Clear
              </button>
            </div>
            <button
              type="button"
              disabled={checkedItems.length === 0}
              onClick={() => openQueue(checkedItems)}
              className="ml-auto rounded border border-[#f59e0b] bg-[#f59e0b] px-3 py-1.5 text-xs font-semibold text-[#0b0d0c] hover:bg-[#f59e0b]/85 disabled:cursor-not-allowed disabled:border-[#242927] disabled:bg-transparent disabled:text-[#8b948f]"
              title="Opens one guarded remediation per group, in sequence, each with its own keep file"
            >
              Remediate All Checked ({checkedTargetCount} in {checkedItems.length} group{checkedItems.length === 1 ? "" : "s"})
            </button>
          </section>

          <p className="font-mono text-xs text-[#8b948f]">
            {groups.length.toLocaleString()} groups · <span className="text-[#f59e0b]">{formatBytes(totalWasted)}</span> reclaimable ·{" "}
            <span className="text-[#10b981]">{hardlinkedCount.toLocaleString()}</span> already hardlinked
            {filter === "reclaimable" && ` · showing ${filtered.length.toLocaleString()}`}
          </p>

          {error ? (
            <div role="alert" className="flex items-center justify-between gap-3 rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-4 text-sm text-[#ef4444]">
              <span>{error}</span>
              <button type="button" onClick={reload} className="rounded border border-[#ef4444]/50 px-2 py-1 text-xs hover:bg-[#ef4444]/10">Retry</button>
            </div>
          ) : loading && groups.length === 0 ? (
            <p role="status" className="p-6 text-center font-mono text-xs text-[#8b948f]">Loading duplicate groups…</p>
          ) : filtered.length === 0 ? (
            <section className="space-y-2 rounded-md border border-dashed border-[#242927] bg-[#131615]/50 p-8 text-center">
              <p className="font-mono text-xs uppercase tracking-widest text-[#8b948f]">
                {groups.length === 0 ? "No Exact Duplicate Groups Indexed Yet" : "Nothing Reclaimable"}
              </p>
              <p className="mx-auto max-w-xl text-sm text-[#8b948f]">
                {groups.length === 0
                  ? "Run the Exact BLAKE3 scan after indexing a source to find byte-identical files."
                  : "Every remaining duplicate group is already hardlinked and wastes 0 B."}
              </p>
            </section>
          ) : (
            <div className={`space-y-4 ${loading ? "opacity-60" : ""}`}>
              {filtered.slice(0, visibleCount).map((group) => (
                <ExactGroupCard
                  key={group.blake3_hash}
                  group={group}
                  selection={resolved.get(group.blake3_hash)}
                  sourceName={sourceName}
                  onSelectionChange={(selection) => setSelection(group.blake3_hash, selection)}
                  onApplyRule={(rule) => applyRuleTo([group], rule)}
                  onRemediate={(keepFile, targets) => openQueue([{ hash: group.blake3_hash, keepFile, targets }])}
                />
              ))}
              {filtered.length > visibleCount && (
                <button
                  type="button"
                  onClick={() => setVisibleCount((count) => count + PAGE_SIZE)}
                  className={`${controlButton} w-full`}
                >
                  Show {Math.min(PAGE_SIZE, filtered.length - visibleCount)} more of {(filtered.length - visibleCount).toLocaleString()} remaining
                </button>
              )}
            </div>
          )}
        </div>
      ) : (
        <div role="tabpanel" aria-label="Merkle Folder Clones">
          <FolderClones reloadKey={folderReloadKey} sourceName={sourceName} />
        </div>
      )}

      <RemediationModal
        open={!!current}
        title={modalTitle}
        keepFile={current?.keepFile}
        targets={current?.targets ?? []}
        onClose={closeModal}
        onCompleted={() => {
          completedCurrent.current = true;
          reload();
        }}
      />
    </div>
  );
}
