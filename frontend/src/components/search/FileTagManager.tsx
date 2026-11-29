"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import {
  attachFileTag,
  detachFileTag,
  fetchFileTags,
  fetchTags,
  type TagRecord,
} from "@/lib/api";
import { isKeepForever, tagColor } from "./tagColor";

const errorText = (cause: unknown, fallback: string) =>
  cause instanceof Error ? cause.message : fallback;

/** Inline drawer that lists, attaches and detaches virtual tags for one file. */
export function FileTagManager({ fileId }: { fileId: number }) {
  const [attached, setAttached] = useState<TagRecord[]>([]);
  const [allTags, setAllTags] = useState<TagRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyTag, setBusyTag] = useState<number | null>(null);
  const [selected, setSelected] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    Promise.all([fetchFileTags(fileId), fetchTags()])
      .then(([fileTags, tags]) => {
        if (!active) return;
        setAttached(fileTags.tags);
        setAllTags(tags.tags);
      })
      .catch((cause) => { if (active) setError(errorText(cause, "Failed to load tags")); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [fileId]);

  const attachedIds = new Set(attached.map((tag) => tag.id));
  const available = allTags.filter((tag) => !attachedIds.has(tag.id));

  async function attach() {
    const tag = available.find((candidate) => String(candidate.id) === selected);
    if (!tag || busyTag !== null) return;
    setBusyTag(tag.id);
    setError("");
    try {
      await attachFileTag(fileId, tag.id);
      setAttached((previous) => [...previous, tag].sort((a, b) => a.name.localeCompare(b.name)));
      setSelected("");
    } catch (cause) {
      setError(errorText(cause, "Failed to attach tag"));
    } finally {
      setBusyTag(null);
    }
  }

  async function detach(tag: TagRecord) {
    if (busyTag !== null) return;
    setBusyTag(tag.id);
    setError("");
    try {
      await detachFileTag(fileId, tag.id);
      setAttached((previous) => previous.filter((item) => item.id !== tag.id));
    } catch (cause) {
      setError(errorText(cause, "Failed to detach tag"));
    } finally {
      setBusyTag(null);
    }
  }

  return (
    <div className="mt-3 space-y-3 rounded border border-[#242927] bg-[#0b0d0c] p-3 font-mono text-xs">
      <div className="flex items-center justify-between gap-2">
        <span className="uppercase tracking-wider text-[#8b948f]">Virtual Tags</span>
        {busyTag !== null && <span role="status" className="text-[#f59e0b]">Saving…</span>}
      </div>

      {loading ? (
        <p role="status" className="text-[#8b948f]">Loading tags…</p>
      ) : (
        <>
          <ul aria-label="Attached tags" className="flex flex-wrap gap-2">
            {attached.length === 0 && <li className="text-[#8b948f]">No tags attached.</li>}
            {attached.map((tag) => {
              const color = tagColor(tag.color);
              return (
                <li key={tag.id}
                  className="inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5"
                  style={{ borderColor: `${color}66`, backgroundColor: `${color}1a`, color }}>
                  <span>{tag.name}</span>
                  {isKeepForever(tag.name) && <span title="Protected from destructive remediation">· locked</span>}
                  <button type="button" onClick={() => void detach(tag)} disabled={busyTag !== null}
                    aria-label={`Detach ${tag.name}`}
                    className="ml-0.5 cursor-pointer px-0.5 text-[#8b948f] hover:text-[#ef4444] disabled:cursor-not-allowed disabled:opacity-40">
                    ×
                  </button>
                </li>
              );
            })}
          </ul>

          {allTags.length === 0 ? (
            <p className="text-[#8b948f]">
              No tags defined yet. Create tags under <Link href="/sources" className="text-[#f59e0b] underline">Sources</Link>.
            </p>
          ) : available.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2">
              <label className="sr-only" htmlFor={`tag-select-${fileId}`}>Tag to attach</label>
              <select id={`tag-select-${fileId}`} value={selected} onChange={(event) => setSelected(event.target.value)}
                className="rounded border border-[#242927] bg-[#131615] px-2 py-1.5 text-[#f3f2ed] focus:border-[#f59e0b] focus:outline-none">
                <option value="">Select tag…</option>
                {available.map((tag) => <option key={tag.id} value={tag.id}>{tag.name}</option>)}
              </select>
              <button type="button" onClick={() => void attach()} disabled={!selected || busyTag !== null}
                className="cursor-pointer rounded border border-[#f59e0b]/60 px-3 py-1.5 text-[#f59e0b] hover:bg-[#f59e0b]/10 disabled:cursor-not-allowed disabled:opacity-40">
                Attach
              </button>
            </div>
          ) : (
            <p className="text-[#8b948f]">All tags attached.</p>
          )}
        </>
      )}

      {error && <p role="alert" className="text-[#ef4444]">{error}</p>}
    </div>
  );
}
