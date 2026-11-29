"use client";

import { useCallback, useEffect, useState } from "react";
import {
  createProtectedPath,
  deleteProtectedPath,
  fetchProtectedPaths,
  formatDate,
  type ProtectedPathRecord,
} from "@/lib/api";

const input = "w-full rounded border border-[#242927] bg-[#0b0d0c] px-3 py-2 font-mono text-xs text-[#f3f2ed] placeholder:text-[#8b948f] focus:border-[#f59e0b] focus:outline-none";

const message = (cause: unknown, fallback: string) => cause instanceof Error ? cause.message : fallback;
const isConflict = (text: string) => /already exists|409/i.test(text);

export function ProtectedPathsPanel() {
  const [paths, setPaths] = useState<ProtectedPathRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [prefix, setPrefix] = useState("");
  const [reason, setReason] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [removing, setRemoving] = useState<number | null>(null);
  const [feedback, setFeedback] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  const load = useCallback(async () => {
    try {
      const { protected_paths } = await fetchProtectedPaths();
      setPaths(protected_paths);
      setLoadError("");
    } catch (cause) {
      setLoadError(message(cause, "Failed to load protected paths"));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    const pathPrefix = prefix.trim();
    if (!pathPrefix) {
      setFeedback({ type: "err", text: "A path prefix is required." });
      return;
    }
    setSubmitting(true);
    setFeedback(null);
    try {
      const created = await createProtectedPath(pathPrefix, reason.trim());
      setPaths((previous) => [...previous, created].sort((a, b) => a.path_prefix.localeCompare(b.path_prefix)));
      setPrefix("");
      setReason("");
      setFeedback({ type: "ok", text: `Protected ${created.path_prefix}` });
    } catch (cause) {
      const text = message(cause, "Failed to add protected path");
      setFeedback({ type: "err", text: isConflict(text) ? `${pathPrefix} is already protected.` : text });
    } finally {
      setSubmitting(false);
    }
  }

  async function remove(record: ProtectedPathRecord) {
    if (removing !== null) return;
    setRemoving(record.id);
    setFeedback(null);
    try {
      await deleteProtectedPath(record.id);
      setPaths((previous) => previous.filter((item) => item.id !== record.id));
      setFeedback({ type: "ok", text: `Removed protection for ${record.path_prefix}` });
    } catch (cause) {
      setFeedback({ type: "err", text: message(cause, "Failed to remove protected path") });
    } finally {
      setRemoving(null);
    }
  }

  return (
    <section aria-labelledby="protected-paths-heading" className="overflow-hidden rounded-md border border-[#242927] bg-[#131615]">
      <div className="flex items-center justify-between border-b border-[#242927] px-5 py-3.5">
        <h2 id="protected-paths-heading" className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">
          Protected Paths ({paths.length})
        </h2>
        <button type="button" onClick={() => void load()} className="cursor-pointer font-mono text-[11px] text-[#f59e0b] hover:underline">
          Refresh
        </button>
      </div>

      <form onSubmit={submit} className="space-y-3 border-b border-[#242927] p-5">
        <p className="text-xs text-[#8b948f]">
          Files under a protected prefix are refused by quarantine, delete, link and rename remediation.
        </p>
        <label className="block space-y-1">
          <span className="font-mono text-[11px] uppercase text-[#8b948f]">Path Prefix *</span>
          <input required value={prefix} onChange={(event) => setPrefix(event.target.value)}
            placeholder="/mnt/originals or Photos/Masters" className={input} />
        </label>
        <label className="block space-y-1">
          <span className="font-mono text-[11px] uppercase text-[#8b948f]">Reason</span>
          <input value={reason} onChange={(event) => setReason(event.target.value)}
            placeholder="Camera originals — never touch" className={input} />
        </label>
        {feedback && (
          <p role={feedback.type === "err" ? "alert" : "status"}
            className={`rounded border px-3 py-2 font-mono text-xs ${feedback.type === "ok" ? "border-[#10b981]/40 bg-[#10b981]/10 text-[#10b981]" : "border-[#ef4444]/40 bg-[#ef4444]/10 text-[#ef4444]"}`}>
            {feedback.text}
          </p>
        )}
        <button type="submit" disabled={submitting || !prefix.trim()}
          className="w-full cursor-pointer rounded border border-[#10b981]/60 py-2 font-mono text-xs font-semibold uppercase tracking-wider text-[#10b981] transition-colors hover:bg-[#10b981]/10 disabled:cursor-not-allowed disabled:opacity-40">
          {submitting ? "Saving…" : "Protect Path"}
        </button>
      </form>

      {loadError ? (
        <p role="alert" className="p-5 font-mono text-xs text-[#ef4444]">Unable to query /api/v1/protected-paths ({loadError}).</p>
      ) : loading ? (
        <p role="status" className="p-5 font-mono text-xs text-[#8b948f]">Loading protected paths…</p>
      ) : paths.length === 0 ? (
        <p className="p-6 text-center font-mono text-xs text-[#8b948f]">No protected paths yet.</p>
      ) : (
        <ul className="max-h-80 divide-y divide-[#242927] overflow-y-auto">
          {paths.map((record) => (
            <li key={record.id} className="flex items-start justify-between gap-3 px-5 py-3">
              <div className="min-w-0 space-y-0.5 font-mono text-xs">
                <p className="break-all text-[#10b981]">{record.path_prefix}</p>
                {record.reason && <p className="break-words text-[#f3f2ed]">{record.reason}</p>}
                <p className="text-[11px] text-[#8b948f]">Added {formatDate(record.created_at)}</p>
              </div>
              <button type="button" onClick={() => void remove(record)} disabled={removing !== null}
                className="shrink-0 cursor-pointer rounded border border-[#242927] px-2.5 py-1 font-mono text-[11px] text-[#8b948f] transition-colors hover:border-[#ef4444] hover:text-[#ef4444] disabled:cursor-not-allowed disabled:opacity-40">
                {removing === record.id ? "Removing…" : "Remove"}
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
