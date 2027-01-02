"use client";

import { Fragment, useCallback, useEffect, useState } from "react";
import { ProtectedPathsPanel } from "@/components/sources/ProtectedPathsPanel";
import { TagsPanel } from "@/components/sources/TagsPanel";
import {
  cancelScan,
  createSource,
  deleteSource,
  fetchSources,
  formatBytes,
  formatDate,
  formatRelativeAge,
  triggerScan,
  updateSource,
  type ScanProgressEvent,
  type SourceItem,
} from "@/lib/api";
import { useTaogEvents, type TaogEventEntry } from "@/lib/sse";

const input = "w-full rounded border border-[#242927] bg-[#0b0d0c] px-3 py-2 font-mono text-xs text-[#f3f2ed] placeholder:text-[#8b948f] focus:border-[#f59e0b] focus:outline-none";
const compactInput = "w-full rounded border border-[#242927] bg-[#0b0d0c] px-2 py-1 font-mono text-xs text-[#f3f2ed] focus:border-[#f59e0b] focus:outline-none";
const rowButton = "cursor-pointer rounded border px-2.5 py-1 font-mono text-[11px] transition-colors disabled:cursor-not-allowed disabled:opacity-40";

type ScanRequest = { state: "pending" } | { state: "queued" } | { state: "error"; message: string };

interface EditDraft {
  name: string;
  host: string;
  root_path: string;
  io_concurrency: string;
  cron_schedule: string;
}

function ScanProgress({ scan }: { scan: ScanProgressEvent }) {
  return (
    <div className="space-y-1.5 font-mono text-[11px] tabular-nums">
      <div className="relative h-1.5 overflow-hidden rounded-full bg-[#242927]" role="progressbar" aria-label={`Scanning source ${scan.source_id}`} aria-valuetext={`${scan.files_visited} files visited`}>
        <div className="absolute inset-y-0 left-0 w-1/3 animate-pulse rounded-full bg-[#f59e0b]" />
        <div className="absolute inset-0 animate-pulse bg-[#f59e0b]/20" />
      </div>
      <div className="flex flex-wrap gap-x-4 gap-y-0.5">
        <span className="text-[#f59e0b]">Scanning…</span>
        <span><span className="text-[#f3f2ed]">{scan.files_visited.toLocaleString()}</span> visited</span>
        <span><span className="text-[#10b981]">{scan.files_indexed.toLocaleString()}</span> indexed</span>
        <span><span className="text-[#ef4444]">{scan.files_deleted.toLocaleString()}</span> deleted</span>
        <span><span className="text-[#06b6d4]">{formatBytes(scan.bytes_visited)}</span> read</span>
        {scan.errors > 0 && <span className="text-[#ef4444]">{scan.errors.toLocaleString()} errors</span>}
      </div>
      {scan.current_path && <p className="truncate text-[#8b948f]" title={scan.current_path}>{scan.current_path}</p>}
    </div>
  );
}

export default function SourcesPage() {
  const [sources, setSources] = useState<SourceItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [scanRequests, setScanRequests] = useState<Record<number, ScanRequest>>({});

  const [name, setName] = useState("");
  const [host, setHost] = useState("");
  const [rootPath, setRootPath] = useState("");
  const [ioConcurrency, setIoConcurrency] = useState("2");
  const [cronSchedule, setCronSchedule] = useState("0 2 * * *");
  const [feedback, setFeedback] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  const [editingId, setEditingId] = useState<number | null>(null);
  const [draft, setDraft] = useState<EditDraft>({ name: "", host: "", root_path: "", io_concurrency: "2", cron_schedule: "" });
  const [mutatingId, setMutatingId] = useState<number | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<number | null>(null);

  const loadSources = useCallback(async () => {
    try {
      const res = await fetchSources();
      setSources(res.sources);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load sources");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void loadSources(); }, [loadSources]);

  const onEvent = useCallback((entry: TaogEventEntry) => {
    if (entry.event !== "scan_complete") return;
    const payload = entry.payload as { source_id?: unknown; success?: unknown; error?: unknown } | null;
    if (payload && typeof payload.source_id === "number") {
      const id = payload.source_id;
      setScanRequests((previous) => {
        if (payload.success === false && typeof payload.error === "string") {
          return { ...previous, [id]: { state: "error", message: payload.error } };
        }
        if (!(id in previous)) return previous;
        const next = { ...previous };
        delete next[id];
        return next;
      });
    }
    void loadSources();
  }, [loadSources]);
  const { status, activeScans } = useTaogEvents({ onEvent, maxEntries: 0 });

  async function stopScan(src: SourceItem) {
    try {
      await cancelScan(src.id);
      setFeedback({ type: "ok", text: `Requested cancellation for "${src.name}".` });
    } catch (err) {
      setFeedback({ type: "err", text: err instanceof Error ? err.message : "Failed to cancel scan" });
    }
  }

  async function startScan(src: SourceItem) {
    if (activeScans[src.id] || scanRequests[src.id]?.state === "pending") return;
    setScanRequests((previous) => ({ ...previous, [src.id]: { state: "pending" } }));
    try {
      await triggerScan(src.id);
      setScanRequests((previous) => ({ ...previous, [src.id]: { state: "queued" } }));
    } catch (err) {
      setScanRequests((previous) => ({
        ...previous,
        [src.id]: { state: "error", message: err instanceof Error ? err.message : "Failed to start scan" },
      }));
    }
  }

  function beginEdit(src: SourceItem) {
    setEditingId(src.id);
    setConfirmDeleteId(null);
    setDraft({
      name: src.name,
      host: src.host,
      root_path: src.root_path,
      io_concurrency: String(src.io_concurrency),
      cron_schedule: src.cron_schedule,
    });
    setFeedback(null);
  }

  async function saveEdit(src: SourceItem) {
    setMutatingId(src.id);
    setFeedback(null);
    try {
      const updated = await updateSource(src.id, {
        name: draft.name.trim(),
        host: draft.host.trim(),
        root_path: draft.root_path.trim(),
        io_concurrency: Math.min(64, Math.max(1, Number(draft.io_concurrency) || 2)),
        cron_schedule: draft.cron_schedule.trim(),
      });
      setSources((prev) => prev.map((item) => (item.id === updated.id ? updated : item)).sort((a, b) => a.name.localeCompare(b.name)));
      setEditingId(null);
      setFeedback({ type: "ok", text: `Updated source "${updated.name}".` });
    } catch (err) {
      setFeedback({ type: "err", text: err instanceof Error ? err.message : "Failed to update source" });
    } finally {
      setMutatingId(null);
    }
  }

  async function toggleEnabled(src: SourceItem) {
    setMutatingId(src.id);
    setFeedback(null);
    try {
      const updated = await updateSource(src.id, { enabled: !src.enabled });
      setSources((prev) => prev.map((item) => (item.id === updated.id ? updated : item)));
      setFeedback({ type: "ok", text: `${updated.enabled ? "Enabled" : "Paused"} scheduled scans for "${updated.name}".` });
    } catch (err) {
      setFeedback({ type: "err", text: err instanceof Error ? err.message : "Failed to update source" });
    } finally {
      setMutatingId(null);
    }
  }

  async function confirmDelete(src: SourceItem) {
    setMutatingId(src.id);
    setFeedback(null);
    try {
      await deleteSource(src.id);
      setSources((prev) => prev.filter((item) => item.id !== src.id));
      setConfirmDeleteId(null);
      if (editingId === src.id) setEditingId(null);
      setFeedback({ type: "ok", text: `Removed source "${src.name}" and its indexed entries.` });
    } catch (err) {
      setFeedback({ type: "err", text: err instanceof Error ? err.message : "Failed to delete source" });
    } finally {
      setMutatingId(null);
    }
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setSubmitting(true);
    setFeedback(null);
    try {
      const created = await createSource({
        name: name.trim(),
        host: host.trim(),
        root_path: rootPath.trim(),
        io_concurrency: Math.min(64, Math.max(1, Number(ioConcurrency) || 2)),
        cron_schedule: cronSchedule.trim(),
      });
      setSources((prev) => [...prev, created].sort((a, b) => a.name.localeCompare(b.name)));
      setName("");
      setHost("");
      setRootPath("");
      setFeedback({ type: "ok", text: `Registered source "${created.name}". Use Scan Now to index it.` });
    } catch (err) {
      setFeedback({ type: "err", text: err instanceof Error ? err.message : "Failed to register source" });
    } finally {
      setSubmitting(false);
    }
  }

  const scanningCount = Object.keys(activeScans).length;

  return (
    <div className="space-y-6">
      <section className="rounded-md border border-[#242927] bg-[#131615] p-5">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">
              Tab 06 // Sources, Protected Paths &amp; Virtual Tags
            </p>
            <h1 className="mt-1 text-xl font-semibold tracking-tight">Storage Sources &amp; Remediation Guards</h1>
            <p className="mt-2 text-sm text-[#8b948f]">
              Register Unraid shares and mounted host trees, schedule automatic cron scans with post-scan snapshots, and fence off protected paths and tagged files.
            </p>
          </div>
          <span className={`whitespace-nowrap rounded border px-2 py-1 font-mono text-[11px] ${
            status === "connected" ? "border-[#10b981]/40 text-[#10b981]" :
            status === "connecting" ? "border-[#f59e0b]/40 text-[#f59e0b]" :
            "border-[#ef4444]/40 text-[#ef4444]"
          }`}>
            {status === "connected" ? `SSE LIVE · ${scanningCount} scanning` : status === "connecting" ? "SSE CONNECTING" : "SSE OFFLINE"}
          </span>
        </div>
      </section>

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-3">
        <form onSubmit={handleSubmit} className="space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5">
          <h2 className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">Add Scan Source</h2>

          <label className="block space-y-1">
            <span className="font-mono text-[11px] uppercase text-[#8b948f]">Source Name *</span>
            <input required value={name} onChange={(e) => setName(e.target.value)} placeholder="unraid-automotive" className={input} />
          </label>

          <label className="block space-y-1">
            <span className="font-mono text-[11px] uppercase text-[#8b948f]">Host *</span>
            <input required value={host} onChange={(e) => setHost(e.target.value)} placeholder="docker-vm.local" className={input} />
          </label>

          <label className="block space-y-1">
            <span className="font-mono text-[11px] uppercase text-[#8b948f]">Root Path *</span>
            <input required value={rootPath} onChange={(e) => setRootPath(e.target.value)} placeholder="/mnt/automotive" className={input} />
          </label>

          <div className="grid grid-cols-2 gap-3">
            <label className="block space-y-1">
              <span className="font-mono text-[11px] uppercase text-[#8b948f]">I/O Workers</span>
              <input type="number" min={1} max={64} value={ioConcurrency} onChange={(e) => setIoConcurrency(e.target.value)} className={input} />
            </label>
            <label className="block space-y-1">
              <span className="font-mono text-[11px] uppercase text-[#8b948f]">Cron Schedule</span>
              <input value={cronSchedule} onChange={(e) => setCronSchedule(e.target.value)} placeholder="0 2 * * *" className={input} />
            </label>
          </div>

          {feedback && (
            <p role={feedback.type === "err" ? "alert" : "status"}
              className={`rounded border px-3 py-2 font-mono text-xs ${feedback.type === "ok" ? "border-[#10b981]/40 bg-[#10b981]/10 text-[#10b981]" : "border-[#ef4444]/40 bg-[#ef4444]/10 text-[#ef4444]"}`}>
              {feedback.text}
            </p>
          )}

          <button type="submit" disabled={submitting}
            className="w-full cursor-pointer rounded bg-[#f59e0b] py-2.5 font-mono text-xs font-semibold uppercase tracking-wider text-[#0b0d0c] transition-colors hover:bg-[#f59e0b]/90 disabled:opacity-50">
            {submitting ? "Saving..." : "Register Source"}
          </button>
        </form>

        <section aria-labelledby="sources-heading" className="overflow-hidden rounded-md border border-[#242927] bg-[#131615] lg:col-span-2">
          <div className="flex items-center justify-between border-b border-[#242927] px-5 py-3.5">
            <h2 id="sources-heading" className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">
              Registered Sources ({sources.length})
            </h2>
            <button type="button" onClick={() => void loadSources()} className="cursor-pointer font-mono text-[11px] text-[#f59e0b] hover:underline">
              Refresh All
            </button>
          </div>

          {error ? (
            <p role="alert" className="p-5 font-mono text-xs text-[#ef4444]">Unable to query /api/v1/sources ({error}).</p>
          ) : loading ? (
            <p role="status" className="p-5 font-mono text-xs text-[#8b948f]">Loading sources...</p>
          ) : sources.length === 0 ? (
            <p className="p-8 text-center font-mono text-xs text-[#8b948f]">
              No storage sources registered yet. Use the form on the left to add your first mount.
            </p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left">
                <thead>
                  <tr className="border-b border-[#242927] bg-[#0b0d0c] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                    <th scope="col" className="px-4 py-2.5">Name</th>
                    <th scope="col" className="px-4 py-2.5">Host / Root</th>
                    <th scope="col" className="px-4 py-2.5">Workers</th>
                    <th scope="col" className="px-4 py-2.5">Cron</th>
                    <th scope="col" className="px-4 py-2.5">Last Scan</th>
                    <th scope="col" className="px-4 py-2.5 text-right">Actions</th>
                  </tr>
                </thead>
                <tbody className="font-mono text-xs">
                  {sources.map((src) => {
                    const scan = activeScans[src.id];
                    const scanRequest = scanRequests[src.id];
                    const busy = !!scan || scanRequest?.state === "pending";
                    const editing = editingId === src.id;
                    const mutating = mutatingId === src.id;
                    const confirmingDelete = confirmDeleteId === src.id;

                    return (
                      <Fragment key={src.id}>
                        <tr className={`border-t border-[#242927] align-top hover:bg-[#0b0d0c]/60 ${scan ? "bg-[#f59e0b]/5" : ""}`}>
                          {editing ? (
                            <>
                              <td className="px-3 py-2">
                                <input aria-label="Edit source name" value={draft.name} onChange={(e) => setDraft({ ...draft, name: e.target.value })} className={compactInput} />
                              </td>
                              <td className="space-y-1 px-3 py-2">
                                <input aria-label="Edit source host" value={draft.host} onChange={(e) => setDraft({ ...draft, host: e.target.value })} className={compactInput} />
                                <input aria-label="Edit source root path" value={draft.root_path} onChange={(e) => setDraft({ ...draft, root_path: e.target.value })} className={compactInput} />
                              </td>
                              <td className="px-3 py-2">
                                <input type="number" min={1} max={64} aria-label="Edit workers" value={draft.io_concurrency} onChange={(e) => setDraft({ ...draft, io_concurrency: e.target.value })} className={`${compactInput} w-16`} />
                              </td>
                              <td className="px-3 py-2">
                                <input aria-label="Edit cron schedule" value={draft.cron_schedule} onChange={(e) => setDraft({ ...draft, cron_schedule: e.target.value })} placeholder="manual" className={`${compactInput} w-28`} />
                              </td>
                              <td className="whitespace-nowrap px-3 py-2 text-[#8b948f]">
                                {src.last_scan_at ? formatRelativeAge(src.last_scan_at) : "never"}
                              </td>
                              <td className="px-3 py-2">
                                <div className="flex justify-end gap-1.5">
                                  <button type="button" disabled={mutating} onClick={() => void saveEdit(src)}
                                    className={`${rowButton} border-[#10b981]/60 text-[#10b981] hover:bg-[#10b981]/10`}>
                                    {mutating ? "Saving…" : "Save"}
                                  </button>
                                  <button type="button" disabled={mutating} onClick={() => setEditingId(null)}
                                    className={`${rowButton} border-[#242927] text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed]`}>
                                    Cancel
                                  </button>
                                </div>
                              </td>
                            </>
                          ) : (
                            <>
                              <td className="px-4 py-2.5">
                                <span className="text-[#f59e0b]">{src.name}</span>
                                {!src.enabled && <span className="ml-2 rounded border border-[#242927] px-1 text-[10px] uppercase text-[#8b948f]">paused</span>}
                              </td>
                              <td className="px-4 py-2.5">
                                <div className="text-[#f3f2ed]">{src.host}</div>
                                <div className="break-all text-[#8b948f]">{src.root_path}</div>
                              </td>
                              <td className="px-4 py-2.5 tabular-nums">{src.io_concurrency}</td>
                              <td className="whitespace-nowrap px-4 py-2.5 text-[#8b948f]">{src.cron_schedule || "manual"}</td>
                              <td className="whitespace-nowrap px-4 py-2.5">
                                {src.last_scan_at ? (
                                  <time dateTime={src.last_scan_at} title={formatDate(src.last_scan_at)} className="text-[#f3f2ed]">
                                    {formatRelativeAge(src.last_scan_at)}
                                  </time>
                                ) : <span className="text-[#8b948f]">never</span>}
                              </td>
                              <td className="px-4 py-2.5">
                                <div className="flex flex-wrap justify-end gap-1.5">
                                  {scan ? (
                                    <button type="button" onClick={() => void stopScan(src)}
                                      className={`${rowButton} border-[#ef4444]/60 text-[#ef4444] hover:bg-[#ef4444]/10`}>
                                      Cancel
                                    </button>
                                  ) : (
                                    <button type="button" onClick={() => void startScan(src)} disabled={busy || mutating}
                                      className={`${rowButton} border-[#f59e0b]/60 text-[#f59e0b] hover:bg-[#f59e0b]/10`}>
                                      {scanRequest?.state === "pending" ? "Starting…" : "Scan Now"}
                                    </button>
                                  )}
                                  <button type="button" disabled={mutating} onClick={() => void toggleEnabled(src)}
                                    className={`${rowButton} ${src.enabled ? "border-[#242927] text-[#8b948f] hover:border-[#f59e0b] hover:text-[#f59e0b]" : "border-[#10b981]/50 text-[#10b981] hover:bg-[#10b981]/10"}`}>
                                    {src.enabled ? "Pause" : "Enable"}
                                  </button>
                                  <button type="button" disabled={mutating} onClick={() => beginEdit(src)}
                                    className={`${rowButton} border-[#242927] text-[#8b948f] hover:border-[#06b6d4] hover:text-[#06b6d4]`}>
                                    Edit
                                  </button>
                                  {confirmingDelete ? (
                                    <>
                                      <button type="button" disabled={busy || mutating} onClick={() => void confirmDelete(src)}
                                        className={`${rowButton} border-[#ef4444] bg-[#ef4444]/15 text-[#ef4444]`}>
                                        {mutating ? "Deleting…" : "Confirm Delete"}
                                      </button>
                                      <button type="button" disabled={mutating} onClick={() => setConfirmDeleteId(null)}
                                        className={`${rowButton} border-[#242927] text-[#8b948f]`}>
                                        Cancel
                                      </button>
                                    </>
                                  ) : (
                                    <button type="button" disabled={busy || mutating} onClick={() => setConfirmDeleteId(src.id)}
                                      className={`${rowButton} border-[#242927] text-[#8b948f] hover:border-[#ef4444] hover:text-[#ef4444]`}>
                                      Delete
                                    </button>
                                  )}
                                </div>
                              </td>
                            </>
                          )}
                        </tr>
                        {(scan || scanRequest?.state === "queued" || scanRequest?.state === "error") && (
                          <tr className={scan ? "bg-[#f59e0b]/5" : ""}>
                            <td colSpan={6} className="px-4 pb-3 pt-0">
                              {scan ? <ScanProgress scan={scan} />
                                : scanRequest?.state === "error" ? (
                                  <p role="alert" className="text-[11px] text-[#ef4444]">Scan failed to start: {scanRequest.message}</p>
                                ) : (
                                  <p role="status" className="text-[11px] text-[#06b6d4]">Scan queued — waiting for walker progress events…</p>
                                )}
                            </td>
                          </tr>
                        )}
                      </Fragment>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <ProtectedPathsPanel />
        <TagsPanel />
      </div>
    </div>
  );
}
