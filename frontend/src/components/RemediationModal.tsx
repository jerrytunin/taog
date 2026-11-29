"use client";

import { useEffect, useId, useRef, useState } from "react";
import {
  executeRemediation,
  formatBytes,
  type ActionMode,
  type FileRecord,
  type RemediationItemStatus,
  type RemediationReport,
} from "@/lib/api";

export interface RemediationModalProps {
  open: boolean;
  onClose: () => void;
  title: string;
  keepFile?: FileRecord | null;
  targets: FileRecord[];
  allowedModes?: ActionMode[];
  defaultMode?: ActionMode;
  onCompleted?: (report: RemediationReport) => void;
}

const defaultModes: ActionMode[] = ["quarantine", "hardlink", "symlink", "delete"];
const statusColors: Record<RemediationItemStatus, string> = {
  planned: "bg-[#10b981]/10 text-[#10b981]",
  succeeded: "bg-[#10b981]/10 text-[#10b981]",
  skipped: "bg-[#f59e0b]/10 text-[#f59e0b]",
  failed: "bg-[#ef4444]/10 text-[#ef4444]",
};
const button = "rounded border border-[#242927] px-3 py-2 text-sm hover:border-[#8b948f] disabled:cursor-not-allowed disabled:opacity-40";

function ReportTable({ report }: { report: RemediationReport }) {
  return (
    <section aria-label={report.dry_run ? "Preview results" : "Execution results"}>
      <h3 className="mb-2 font-semibold">{report.dry_run ? "Dry-run preview" : "Execution results"}</h3>
      <p role="status" className="mb-3 text-sm">
        {report.succeeded} {report.dry_run ? "planned" : "succeeded"} · {report.skipped} skipped · {report.failed} failed
        {" · "}{formatBytes(report.bytes_reclaimed)} {report.dry_run ? "projected reclaimable" : "reclaimed"}
      </p>
      <div className="max-h-64 overflow-auto rounded border border-[#242927]">
        <table className="w-full text-left text-sm">
          <thead className="bg-[#131615] text-[#8b948f]">
            <tr>{["Target", "Status", "Details", "Bytes"].map((col) => <th key={col} scope="col" className="p-2">{col}</th>)}</tr>
          </thead>
          <tbody>
            {(report.results ?? []).map((item, index) => (
              <tr key={index} className="border-t border-[#242927] align-top">
                <td className="break-all p-2 font-mono">{item.path || (item.event_id ? `Event ${item.event_id}` : `File ${item.file_id ?? "unknown"}`)}</td>
                <td className="p-2"><span className={`rounded px-2 py-1 ${statusColors[item.status]}`}>{item.status}</span></td>
                <td className="break-all p-2">
                  {item.message && <div>{item.message}</div>}
                  {item.error && <div className="text-[#ef4444]">{item.error}</div>}
                  {item.destination && <div className="font-mono text-[#8b948f]">To {item.destination}</div>}
                </td>
                <td className="whitespace-nowrap p-2">{formatBytes(item.bytes_reclaimed)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

export function RemediationModal(props: RemediationModalProps) {
  if (!props.open) return null;
  // A different selection requires a fresh preview and delete confirmation.
  const key = JSON.stringify([props.keepFile?.id, props.targets.map((file) => file.id), props.allowedModes ?? defaultModes, props.defaultMode]);
  return <RemediationDialog key={key} {...props} />;
}

function RemediationDialog({ title, targets, keepFile, allowedModes = defaultModes, defaultMode, onClose, onCompleted }: RemediationModalProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const usable = (choice: ActionMode) => !!keepFile || (choice !== "hardlink" && choice !== "symlink");
  const [mode, setMode] = useState<ActionMode | undefined>(() =>
    defaultMode && allowedModes.includes(defaultMode) && usable(defaultMode) ? defaultMode : allowedModes.find(usable),
  );
  const [confirmed, setConfirmed] = useState(false);
  const [report, setReport] = useState<RemediationReport | null>(null);
  const [pending, setPending] = useState<"preview" | "execute" | null>(null);
  const [error, setError] = useState("");
  const inFlight = useRef(false);
  const canPreview = !!mode && targets.length > 0 && !pending;
  const canExecute = canPreview && report?.dry_run && report.mode === mode && report.succeeded > 0 && (mode !== "delete" || confirmed);

  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    return () => element?.close();
  }, []);

  async function submit(dryRun: boolean) {
    if (!mode || inFlight.current || !(dryRun ? canPreview : canExecute)) return;
    inFlight.current = true;
    setPending(dryRun ? "preview" : "execute");
    setReport(null);
    setConfirmed(false);
    setError("");
    let result: RemediationReport;
    try {
      result = await executeRemediation({
        mode, target_file_ids: targets.map((file) => file.id), keep_file_id: keepFile?.id, dry_run: dryRun,
      });
      setReport(result);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Remediation request failed.");
      return;
    } finally {
      inFlight.current = false;
      setPending(null);
    }
    if (!dryRun) onCompleted?.(result);
  }

  return (
    <dialog ref={dialog} role="dialog" aria-modal="true" aria-labelledby={titleId}
      onCancel={(event) => { event.preventDefault(); onClose(); }}
      className="fixed inset-0 m-auto max-h-[90dvh] w-[min(48rem,94vw)] overflow-auto rounded-lg border border-[#242927] bg-[#0b0d0c] p-5 text-[#f3f2ed] shadow-xl backdrop:bg-black/75">
      <header className="mb-5 flex items-center justify-between gap-3">
        <h2 id={titleId} className="text-lg font-semibold">{title}</h2>
        <button type="button" onClick={onClose} className={button}>Close</button>
      </header>
      <div className="space-y-5">
        {keepFile && <section>
          <h3 className="font-semibold">Keep File</h3>
          <p className="break-all font-mono text-sm">{keepFile.rel_path} · Source {keepFile.source_id} · {formatBytes(keepFile.size_bytes)}</p>
        </section>}
        <section>
          <h3 className="mb-2 font-semibold">Targets · {targets.length} · {formatBytes(targets.reduce((sum, file) => sum + file.size_bytes, 0))}</h3>
          <ul className="max-h-40 overflow-y-auto rounded bg-[#131615] px-3">
            {targets.map((file) => <li key={file.id} className="flex justify-between gap-3 border-b border-[#242927] py-2 font-mono text-xs last:border-0">
              <span className="break-all">{file.rel_path} · Source {file.source_id}</span><span className="shrink-0 text-[#8b948f]">{formatBytes(file.size_bytes)}</span>
            </li>)}
          </ul>
        </section>
        <fieldset disabled={!!pending}>
          <legend className="mb-2 font-semibold">Action</legend>
          <div className="flex flex-wrap gap-2">{allowedModes.map((choice) => (
            <button key={choice} type="button" disabled={!usable(choice)} aria-pressed={choice === mode}
              title={!usable(choice) ? "Select a keep file to enable linking" : undefined}
              className={`${button} aria-pressed:border-[#f59e0b] aria-pressed:text-[#f59e0b]`}
              onClick={() => { if (choice !== mode) { setMode(choice); setConfirmed(false); setReport(null); setError(""); } }}>
              {choice.replaceAll("_", " ")}
            </button>
          ))}</div>
        </fieldset>
        <button type="button" disabled={!canPreview} onClick={() => void submit(true)} className={button}>Run Dry-Run Preview</button>
        {pending && <p role="status">{pending === "preview" ? "Running preview…" : "Executing remediation…"}</p>}
        {error && <p role="alert" className="text-[#ef4444]">{error}</p>}
        {report && <ReportTable report={report} />}
        {mode === "delete" && <label className="flex items-center gap-2 text-sm text-[#f59e0b]">
          <input type="checkbox" checked={confirmed} disabled={!report?.dry_run || !!pending} onChange={(event) => setConfirmed(event.target.checked)} />
          Permanently delete un-quarantined files from disk
        </label>}
        <button type="button" disabled={!canExecute} onClick={() => void submit(false)} className={`${button} bg-[#f59e0b] font-semibold text-[#0b0d0c]`}>Execute Remediation</button>
      </div>
    </dialog>
  );
}
