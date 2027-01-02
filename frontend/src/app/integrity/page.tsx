"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { RemediationModal } from "@/components/RemediationModal";
import { FileDetailDrawer } from "@/components/search/FileDetailDrawer";
import {
  cancelJob,
  executeRemediation,
  fetchBitRot,
  fetchIssues,
  fetchSources,
  formatDate,
  healBitRot,
  startEngineJob,
  type ActionMode,
  type BitRotListResponse,
  type FileRecord,
  type HealthIssue,
  type JobRecord,
  type SourceItem,
} from "@/lib/api";
import { useTaogEvents } from "@/lib/sse";

const panel = "space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5";
const button = "cursor-pointer rounded border border-[#242927] bg-[#131615] px-3 py-2 text-sm hover:border-[#8b948f] disabled:cursor-not-allowed disabled:opacity-40 aria-pressed:border-[#f59e0b] aria-pressed:text-[#f59e0b]";
const issueFilters = ["All Issues", "Extension Mismatch", "Corrupt Files"] as const;
const PAGE_SIZE = 100;
type Status = "open" | "healed" | "";
type IssueFilter = typeof issueFilters[number];

function issueKindParam(filter: IssueFilter): "all" | "mismatch" | "corrupt" {
  if (filter === "Corrupt Files") return "corrupt";
  if (filter === "Extension Mismatch") return "mismatch";
  return "all";
}

function Digest({ label, value }: { label: string; value: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-xs text-[#8b948f]">{label}</dt>
      <dd title={value} className="truncate select-all font-mono text-xs">{value}</dd>
    </div>
  );
}

export default function IntegrityPage() {
  const [sources, setSources] = useState<SourceItem[]>([]);
  const [source, setSource] = useState<number>();
  const [status, setStatus] = useState<Status>("open");
  const [filter, setFilter] = useState<IssueFilter>("All Issues");
  const [page, setPage] = useState(0);
  const [events, setEvents] = useState<BitRotListResponse | null>(null);
  const [issues, setIssues] = useState<HealthIssue[] | null>(null);
  const [issuesTotal, setIssuesTotal] = useState(0);
  const [eventRevision, refreshEvents] = useState(0);
  const [issueRevision, refreshIssues] = useState(0);
  const [eventError, setEventError] = useState("");
  const [issueError, setIssueError] = useState("");
  const [sourceError, setSourceError] = useState("");
  const [notice, setNotice] = useState("");
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState("");
  const [inspectFileId, setInspectFileId] = useState<number | null>(null);
  const [quarantineTarget, setQuarantineTarget] = useState<FileRecord | null>(null);

  const sourceNames = useMemo(() => new Map(sources.map((s) => [s.id, s.name])), [sources]);
  const sourceLabel = useCallback((id: number) => sourceNames.get(id) ?? `src ${id}`, [sourceNames]);

  const { activeJobs } = useTaogEvents({
    maxEntries: 0,
    onEvent: (e) => {
      if (["bitrot_detected", "bitrot_healed", "scrub_complete"].includes(e.event)) refreshEvents((v) => v + 1);
      if (e.event === "job_complete" && e.payload && typeof e.payload === "object" && "kind" in e.payload) {
        const job = e.payload as JobRecord;
        if (job.kind === "integrity_scrub") {
          setBusy((prev) => (prev === "scrub" ? "" : prev));
          if (job.status === "completed") {
            setNotice(`Bit-rot scrub complete${job.message ? `: ${job.message}` : "."}`);
            refreshEvents((v) => v + 1);
          } else {
            setActionError(job.status === "cancelled" ? "Bit-rot scrub cancelled." : (job.error || "Bit-rot scrub failed"));
          }
        } else if (job.kind === "integrity_inspect") {
          setBusy((prev) => (prev === "inspect" ? "" : prev));
          if (job.status === "completed") {
            setNotice(`Inspection complete${job.message ? `: ${job.message}` : "."}`);
            refreshIssues((v) => v + 1);
          } else {
            setActionError(job.status === "cancelled" ? "Inspection cancelled." : (job.error || "Inspection failed"));
          }
        }
      }
    },
  });
  const runningScrub = Object.values(activeJobs).find((j) => j.kind === "integrity_scrub");
  const runningInspect = Object.values(activeJobs).find((j) => j.kind === "integrity_inspect");

  useEffect(() => {
    fetchSources().then((r) => setSources(r.sources)).catch((e) => setSourceError(String(e)));
  }, []);

  useEffect(() => {
    let active = true;
    setEventError("");
    setEvents(null);
    fetchBitRot(status)
      .then((r) => { if (active) setEvents(r); })
      .catch((e) => { if (active) setEventError(String(e)); });
    return () => { active = false; };
  }, [status, eventRevision]);

  useEffect(() => {
    let active = true;
    setIssueError("");
    setIssues(null);
    fetchIssues({
      sourceId: source,
      kind: issueKindParam(filter),
      limit: PAGE_SIZE,
      offset: page * PAGE_SIZE,
    })
      .then((r) => {
        if (!active) return;
        setIssues(r.issues);
        setIssuesTotal(r.total);
      })
      .catch((e) => { if (active) setIssueError(String(e)); });
    return () => { active = false; };
  }, [source, filter, page, issueRevision]);

  async function act(key: string, perform: () => Promise<string>) {
    setBusy(key);
    setNotice("");
    setActionError("");
    try {
      setNotice(await perform());
    } catch (e) {
      setActionError(String(e));
    } finally {
      setBusy("");
    }
  }

  async function scrub() {
    setBusy("scrub");
    setNotice("");
    setActionError("");
    try {
      await startEngineJob("/integrity/scrub", source);
      setNotice("Bit-rot scrub started in background — updates live over SSE.");
    } catch (e) {
      setBusy("");
      setActionError(String(e));
    }
  }

  async function inspect() {
    setBusy("inspect");
    setNotice("");
    setActionError("");
    try {
      await startEngineJob("/integrity/inspect", source);
      setNotice("File health inspection started in background — updates live over SSE.");
    } catch (e) {
      setBusy("");
      setActionError(String(e));
    }
  }

  function heal(id: number) {
    return act(`heal-${id}`, async () => {
      const r = await healBitRot(id);
      refreshEvents((v) => v + 1);
      return `Restored ${r.restored_bytes} bytes to file #${r.file_id} from file #${r.healed_from_file_id}. Verified BLAKE3: ${r.verified_blake3}`;
    });
  }

  function fix(id: number, dryRun: boolean) {
    return act(`fix-${id}`, async () => {
      const r = await executeRemediation({ mode: "fix_extension", target_file_ids: [id], dry_run: dryRun });
      refreshIssues((v) => v + 1);
      const item = r.results[0];
      if (!item || item.status === "failed" || item.error) throw new Error(item?.error || item?.message || "No extension fix was completed.");
      return [`File #${id} · ${item.status}`, item.destination, item.message].filter(Boolean).join(" · ");
    });
  }

  const visibleEvents = events?.events.filter((e) => source === undefined || events.files[e.file_id]?.source_id === source);
  const startIdx = issuesTotal > 0 ? page * PAGE_SIZE + 1 : 0;
  const endIdx = issues ? Math.min(issuesTotal, page * PAGE_SIZE + issues.length) : 0;
  const hasPrev = page > 0;
  const hasNext = (page + 1) * PAGE_SIZE < issuesTotal;
  const quarantineModes: ActionMode[] = quarantineTarget?.ext_mismatch ? ["quarantine", "fix_extension"] : ["quarantine"];

  return (
    <div className="space-y-5 text-[#f3f2ed]">
      <section className={panel}>
        <h1 className="text-2xl font-semibold">Bit-Rot &amp; File Health</h1>
        <div className="flex flex-wrap gap-2">
          <select
            aria-label="Source"
            className={button}
            disabled={!!busy}
            value={source ?? ""}
            onChange={(e) => {
              setSource(Number(e.target.value) || undefined);
              setPage(0);
              setNotice("");
              setActionError("");
            }}
          >
            <option value="">All Sources</option>
            {sources.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
          </select>
          {runningScrub ? (
            <button className={`${button} border-[#ef4444]/60 text-[#ef4444]`} onClick={() => void cancelJob(runningScrub.id).catch(() => {})}>
              Cancel Scrub
            </button>
          ) : (
            <button className={button} disabled={!!busy || !!runningInspect} onClick={() => void scrub()}>
              {busy === "scrub" ? "Starting…" : "Run Bit-Rot Scrub"}
            </button>
          )}
          {runningInspect ? (
            <button className={`${button} border-[#ef4444]/60 text-[#ef4444]`} onClick={() => void cancelJob(runningInspect.id).catch(() => {})}>
              Cancel Inspection
            </button>
          ) : (
            <button className={button} disabled={!!busy || !!runningScrub} onClick={() => void inspect()}>
              {busy === "inspect" ? "Starting…" : "Inspect File Health"}
            </button>
          )}
        </div>
        {sourceError && <p role="alert">{sourceError}</p>}
        {notice && <p role="status" className="break-all border-l-2 border-[#10b981] pl-3 text-sm">{notice}</p>}
        {actionError && <p role="alert" className="text-[#ef4444]">{actionError}</p>}
      </section>

      <section className={panel}>
        <h2 className="text-lg font-semibold">Bit-Rot Events</h2>
        <div role="group" aria-label="Event status" className="flex gap-2">
          {(["open", "healed", ""] as const).map((s) => (
            <button key={s} className={button} aria-pressed={s === status} onClick={() => setStatus(s)}>
              {s || "all"}
            </button>
          ))}
        </div>
        {eventError ? <p role="alert">{eventError}</p> : !visibleEvents ? <p>Loading events…</p> : !visibleEvents.length && <p>No matching events.</p>}
        {visibleEvents?.map((ev) => {
          const file = events?.files[ev.file_id];
          const donor = ev.healed_from_file_id;
          return (
            <article key={ev.id} className="space-y-3 rounded border border-[#242927] p-4">
              <header className="flex justify-between gap-3">
                <h3 className="break-all font-semibold">{file?.filename || `File #${ev.file_id}`}</h3>
                <span className={ev.status === "open" ? "font-mono text-[#ef4444]" : "font-mono text-[#10b981]"}>
                  {ev.status.toUpperCase()}
                </span>
              </header>
              {file && <p className="break-all font-mono text-xs text-[#8b948f]">{file.rel_path}</p>}
              <dl className="grid gap-3 sm:grid-cols-2">
                <Digest label="Expected BLAKE3" value={ev.expected_blake3} />
                <Digest label="Actual BLAKE3" value={ev.actual_blake3} />
              </dl>
              <p className="text-xs">
                Detected {formatDate(ev.detected_at)}
                {ev.healed_at && ` · Healed ${formatDate(ev.healed_at)}`}
                {donor != null && ` · Donor #${donor} ${events?.files[donor]?.rel_path || ""}`}
              </p>
              {ev.status === "open" && (
                <button className={button} disabled={!!busy} onClick={() => void heal(ev.id)}>
                  {busy === `heal-${ev.id}` && <span aria-hidden className="mr-2 inline-block size-3 animate-spin rounded-full border-2 border-[#8b948f] border-t-[#06b6d4]" />}
                  Self-Heal from Healthy Copy
                </button>
              )}
            </article>
          );
        })}
      </section>

      <section className={panel}>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-lg font-semibold">Magic-Byte &amp; Corrupt File Issues</h2>
          {issues && !issueError && (
            <span className="font-mono text-xs text-[#8b948f]">
              Showing <span className="text-[#f3f2ed]">{startIdx.toLocaleString()}–{endIdx.toLocaleString()}</span> of{" "}
              <span className="text-[#f3f2ed]">{issuesTotal.toLocaleString()}</span> issue{issuesTotal === 1 ? "" : "s"}
            </span>
          )}
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div role="group" aria-label="Issue type" className="flex flex-wrap gap-2">
            {issueFilters.map((f) => (
              <button
                key={f}
                className={button}
                aria-pressed={filter === f}
                onClick={() => {
                  setFilter(f);
                  setPage(0);
                }}
              >
                {f}
              </button>
            ))}
          </div>
          {issuesTotal > PAGE_SIZE && (
            <div className="flex items-center gap-2">
              <button type="button" className={button} disabled={!hasPrev} onClick={() => setPage((p) => Math.max(0, p - 1))}>
                Previous
              </button>
              <button type="button" className={button} disabled={!hasNext} onClick={() => setPage((p) => p + 1)}>
                Next
              </button>
            </div>
          )}
        </div>
        {issueError ? (
          <p role="alert" className="text-[#ef4444]">{issueError}</p>
        ) : !issues ? (
          <p>Loading issues…</p>
        ) : !issues.length ? (
          <p>No matching issues.</p>
        ) : (
          <>
            <div className="overflow-x-auto">
              <table className="w-full text-left text-sm">
                <thead className="text-[#8b948f]">
                  <tr>
                    {["File ID", "Relative path", "Detected MIME", "Status", "Actions"].map((h) => (
                      <th className="p-2" scope="col" key={h}>{h}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {issues.map((i) => (
                    <tr key={i.file_id} className="border-t border-[#242927] align-top hover:bg-[#0b0d0c]/50">
                      <td className="p-2 font-mono">
                        <button
                          type="button"
                          onClick={() => setInspectFileId(i.file_id)}
                          className="cursor-pointer text-[#06b6d4] hover:underline"
                        >
                          #{i.file_id}
                        </button>
                      </td>
                      <td className="break-all p-2 font-mono">
                        <button
                          type="button"
                          onClick={() => setInspectFileId(i.file_id)}
                          className="cursor-pointer text-left text-[#f3f2ed] hover:text-[#f59e0b] hover:underline"
                        >
                          {i.rel_path}
                        </button>
                      </td>
                      <td className="p-2">{i.detected_mime}</td>
                      <td className="p-2 font-mono">
                        {i.is_corrupt && <span className="block text-[#ef4444]">CORRUPT</span>}
                        {i.ext_mismatch && <span className="block text-[#f59e0b]">EXT MISMATCH</span>}
                      </td>
                      <td className="p-2">
                        {i.ext_mismatch && !i.is_corrupt && (
                          <div className="flex flex-wrap gap-2">
                            <button className={button} disabled={!!busy} onClick={() => void fix(i.file_id, true)}>Preview Fix</button>
                            <button className={button} disabled={!!busy} onClick={() => void fix(i.file_id, false)}>Fix Extension</button>
                          </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {issuesTotal > PAGE_SIZE && (
              <div className="flex items-center justify-end gap-2">
                <button type="button" className={button} disabled={!hasPrev} onClick={() => setPage((p) => Math.max(0, p - 1))}>
                  Previous
                </button>
                <button type="button" className={button} disabled={!hasNext} onClick={() => setPage((p) => p + 1)}>
                  Next
                </button>
              </div>
            )}
          </>
        )}
      </section>

      <FileDetailDrawer
        fileId={inspectFileId}
        sourceName={sourceLabel}
        onClose={() => setInspectFileId(null)}
        onQuarantine={(file) => {
          setInspectFileId(null);
          setQuarantineTarget(file);
        }}
      />

      <RemediationModal
        open={quarantineTarget !== null}
        onClose={() => setQuarantineTarget(null)}
        title={quarantineTarget ? `Quarantine ${quarantineTarget.filename}` : "Quarantine"}
        targets={quarantineTarget ? [quarantineTarget] : []}
        allowedModes={quarantineModes}
        defaultMode="quarantine"
        onCompleted={() => refreshIssues((v) => v + 1)}
      />
    </div>
  );
}
