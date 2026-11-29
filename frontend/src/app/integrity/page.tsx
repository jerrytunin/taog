"use client";

import { useEffect, useState } from "react";
import { executeRemediation, fetchBitRot, fetchIssues, fetchSources, formatDate, healBitRot,
  runInspect, runScrub, type BitRotListResponse, type HealthIssue, type SourceItem } from "@/lib/api";
import { useTaogEvents } from "@/lib/sse";

const panel = "space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5";
const button = "rounded border border-[#242927] bg-[#131615] px-3 py-2 text-sm hover:border-[#8b948f] disabled:opacity-40 aria-pressed:border-[#f59e0b] aria-pressed:text-[#f59e0b]";
const issueFilters = ["All Issues", "Extension Mismatch", "Corrupt Files"] as const;
type Status = "open" | "healed" | "";

function Digest({ label, value }: { label: string; value: string }) {
  return <div className="min-w-0"><dt className="text-xs text-[#8b948f]">{label}</dt>
    <dd title={value} className="truncate select-all font-mono text-xs">{value}</dd></div>;
}

export default function IntegrityPage() {
  const [sources, setSources] = useState<SourceItem[]>([]);
  const [source, setSource] = useState<number>();
  const [status, setStatus] = useState<Status>("open");
  const [filter, setFilter] = useState<typeof issueFilters[number]>("All Issues");
  const [events, setEvents] = useState<BitRotListResponse | null>(null);
  const [issues, setIssues] = useState<HealthIssue[] | null>(null);
  const [eventRevision, refreshEvents] = useState(0);
  const [issueRevision, refreshIssues] = useState(0);
  const [eventError, setEventError] = useState("");
  const [issueError, setIssueError] = useState("");
  const [sourceError, setSourceError] = useState("");
  const [notice, setNotice] = useState("");
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState("");
  useTaogEvents({ maxEntries: 0, onEvent: e => {
    if (["bitrot_detected", "bitrot_healed", "scrub_complete"].includes(e.event)) refreshEvents(v => v + 1);
  } });
  useEffect(() => { fetchSources().then(r => setSources(r.sources)).catch(e => setSourceError(String(e))); }, []);
  useEffect(() => {
    let active = true;
    setEventError(""); setEvents(null);
    fetchBitRot(status).then(r => { if (active) setEvents(r); })
      .catch(e => { if (active) setEventError(String(e)); });
    return () => { active = false; };
  }, [status, eventRevision]);
  useEffect(() => {
    let active = true;
    setIssueError(""); setIssues(null);
    fetchIssues(source).then(r => { if (active) setIssues(r.issues); })
      .catch(e => { if (active) setIssueError(String(e)); });
    return () => { active = false; };
  }, [source, issueRevision]);

  async function act(key: string, perform: () => Promise<string>) {
    setBusy(key); setNotice(""); setActionError("");
    try { setNotice(await perform()); } catch (e) { setActionError(String(e)); } finally { setBusy(""); }
  }
  function scrub() {
    return act("scrub", async () => {
      const r = await runScrub(source);
      refreshEvents(v => v + 1);
      return `Checked ${r.files_checked} · Healthy ${r.files_healthy} · Skipped (changed) ${r.files_skipped_changed} · Missing ${r.files_missing} · Unreadable ${r.files_unreadable} · Bit-rot detected ${r.bit_rot_detected}`;
    });
  }
  function inspect() {
    return act("inspect", async () => {
      const r = await runInspect(source);
      refreshIssues(v => v + 1);
      return `Inspection complete · ${r.issues.length} issues`;
    });
  }
  function heal(id: number) {
    return act(`heal-${id}`, async () => {
      const r = await healBitRot(id);
      refreshEvents(v => v + 1);
      return `Restored ${r.restored_bytes} bytes to file #${r.file_id} from file #${r.healed_from_file_id}. Verified BLAKE3: ${r.verified_blake3}`;
    });
  }
  function fix(id: number, dryRun: boolean) {
    return act(`fix-${id}`, async () => {
      const r = await executeRemediation({ mode: "fix_extension", target_file_ids: [id], dry_run: dryRun });
      refreshIssues(v => v + 1);
      const item = r.results[0];
      if (!item || item.status === "failed" || item.error) throw new Error(item?.error || item?.message || "No extension fix was completed.");
      return [`File #${id} · ${item.status}`, item.destination, item.message].filter(Boolean).join(" · ");
    });
  }
  const visibleEvents = events?.events.filter(e => source === undefined || events.files[e.file_id]?.source_id === source);
  const visibleIssues = issues?.filter(i => filter === "All Issues" || (filter === "Corrupt Files" ? i.is_corrupt : i.ext_mismatch));
  return <div className="space-y-5 text-[#f3f2ed]">
    <section className={panel}><h1 className="text-2xl font-semibold">Bit-Rot &amp; File Health</h1>
      <div className="flex flex-wrap gap-2">
        <select aria-label="Source" className={button} disabled={!!busy} value={source ?? ""} onChange={e => {
          setSource(Number(e.target.value) || undefined); setNotice(""); setActionError("");
        }}><option value="">All Sources</option>{sources.map(s => <option key={s.id} value={s.id}>{s.name}</option>)}</select>
        <button className={button} disabled={!!busy} onClick={scrub}>{busy === "scrub" ? "Scrubbing…" : "Run Bit-Rot Scrub"}</button>
        <button className={button} disabled={!!busy} onClick={inspect}>{busy === "inspect" ? "Inspecting…" : "Inspect File Health"}</button>
      </div>
      {sourceError && <p role="alert">{sourceError}</p>}
      {notice && <p role="status" className="break-all border-l-2 border-[#10b981] pl-3 text-sm">{notice}</p>}
      {actionError && <p role="alert" className="text-[#ef4444]">{actionError}</p>}
    </section>
    <section className={panel}><h2 className="text-lg font-semibold">Bit-Rot Events</h2>
      <div role="group" aria-label="Event status" className="flex gap-2">{(["open", "healed", ""] as const).map(s =>
        <button key={s} className={button} aria-pressed={s === status} onClick={() => setStatus(s)}>{s || "all"}</button>)}</div>
      {eventError ? <p role="alert">{eventError}</p> : !visibleEvents ? <p>Loading events…</p> : !visibleEvents.length && <p>No matching events.</p>}
      {visibleEvents?.map(ev => {
        const file = events?.files[ev.file_id];
        const donor = ev.healed_from_file_id;
        return <article key={ev.id} className="space-y-3 rounded border border-[#242927] p-4">
          <header className="flex justify-between gap-3"><h3 className="break-all font-semibold">{file?.filename || `File #${ev.file_id}`}</h3>
            <span className={ev.status === "open" ? "font-mono text-[#ef4444]" : "font-mono text-[#10b981]"}>{ev.status.toUpperCase()}</span></header>
          {file && <p className="break-all font-mono text-xs text-[#8b948f]">{file.rel_path}</p>}
          <dl className="grid gap-3 sm:grid-cols-2"><Digest label="Expected BLAKE3" value={ev.expected_blake3} /><Digest label="Actual BLAKE3" value={ev.actual_blake3} /></dl>
          <p className="text-xs">Detected {formatDate(ev.detected_at)}
            {ev.healed_at && ` · Healed ${formatDate(ev.healed_at)}`}{donor != null && ` · Donor #${donor} ${events?.files[donor]?.rel_path || ""}`}</p>
          {ev.status === "open" && <button className={button} disabled={!!busy} onClick={() => heal(ev.id)}>
            {busy === `heal-${ev.id}` && <span aria-hidden className="mr-2 inline-block size-3 animate-spin rounded-full border-2 border-[#8b948f] border-t-[#06b6d4]" />}Self-Heal from Healthy Copy</button>}
        </article>;
      })}
    </section>
    <section className={panel}><h2 className="text-lg font-semibold">Magic-Byte &amp; Corrupt File Issues</h2>
      <div role="group" aria-label="Issue type" className="flex flex-wrap gap-2">{issueFilters.map(f =>
        <button key={f} className={button} aria-pressed={filter === f} onClick={() => setFilter(f)}>{f}</button>)}</div>
      {issueError ? <p role="alert">{issueError}</p> : !visibleIssues ? <p>Loading issues…</p> : !visibleIssues.length ? <p>No matching issues.</p> :
        <div className="overflow-x-auto"><table className="w-full text-left text-sm"><thead className="text-[#8b948f]"><tr>
          {["File ID", "Relative path", "Detected MIME", "Status", "Actions"].map(h => <th className="p-2" scope="col" key={h}>{h}</th>)}
        </tr></thead><tbody>{visibleIssues.map(i => <tr key={i.file_id} className="border-t border-[#242927] align-top">
          <td className="p-2">{i.file_id}</td><td className="break-all p-2 font-mono">{i.rel_path}</td><td className="p-2">{i.detected_mime}</td>
          <td className="p-2 font-mono">{i.is_corrupt && <span className="block text-[#ef4444]">CORRUPT</span>}{i.ext_mismatch && <span className="block text-[#f59e0b]">EXT MISMATCH</span>}</td>
          <td className="p-2">{i.ext_mismatch && !i.is_corrupt && <div className="flex flex-wrap gap-2">
            <button className={button} disabled={!!busy} onClick={() => fix(i.file_id, true)}>Preview Fix</button>
            <button className={button} disabled={!!busy} onClick={() => fix(i.file_id, false)}>Fix Extension</button></div>}</td>
        </tr>)}</tbody></table></div>}
    </section>
  </div>;
}
