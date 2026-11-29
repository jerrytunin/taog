"use client";

import { useCallback, useEffect, useState } from "react";
import { createTag, deleteTag, fetchTags, type TagRecord } from "@/lib/api";
import { isKeepForever, tagColor } from "@/components/search/tagColor";

const SWATCHES = [
  { value: "#f59e0b", label: "Amber" },
  { value: "#10b981", label: "Emerald" },
  { value: "#ef4444", label: "Crimson" },
  { value: "#06b6d4", label: "Cyan" },
  { value: "#8b948f", label: "Slate" },
  { value: "#f3f2ed", label: "Bone" },
];
const KEEP_FOREVER = "#keep-forever";

const message = (cause: unknown, fallback: string) => cause instanceof Error ? cause.message : fallback;
const isConflict = (text: string) => /already exists|409/i.test(text);

export function TagsPanel() {
  const [tags, setTags] = useState<TagRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [name, setName] = useState("");
  const [color, setColor] = useState(SWATCHES[0].value);
  const [submitting, setSubmitting] = useState(false);
  const [deleting, setDeleting] = useState<number | null>(null);
  const [feedback, setFeedback] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  const load = useCallback(async () => {
    try {
      const result = await fetchTags();
      setTags(result.tags);
      setLoadError("");
    } catch (cause) {
      setLoadError(message(cause, "Failed to load tags"));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const hasKeepForever = tags.some((tag) => isKeepForever(tag.name));

  async function create(tagName: string, tagColorValue: string) {
    const trimmed = tagName.trim();
    if (!trimmed) {
      setFeedback({ type: "err", text: "A tag name is required." });
      return;
    }
    setSubmitting(true);
    setFeedback(null);
    try {
      const created = await createTag(trimmed, tagColorValue);
      setTags((previous) => [...previous, created].sort((a, b) => a.name.localeCompare(b.name)));
      setName("");
      setFeedback({
        type: "ok",
        text: isKeepForever(created.name)
          ? `${created.name} created — tagged files are now refused by destructive remediation.`
          : `Created ${created.name}`,
      });
    } catch (cause) {
      const text = message(cause, "Failed to create tag");
      setFeedback({ type: "err", text: isConflict(text) ? `${trimmed} already exists.` : text });
    } finally {
      setSubmitting(false);
    }
  }

  async function remove(tag: TagRecord) {
    if (deleting !== null) return;
    if (isKeepForever(tag.name) && !window.confirm(`Delete ${tag.name}? Files tagged with it lose their remediation protection.`)) return;
    setDeleting(tag.id);
    setFeedback(null);
    try {
      await deleteTag(tag.id);
      setTags((previous) => previous.filter((item) => item.id !== tag.id));
      setFeedback({ type: "ok", text: `Deleted ${tag.name}` });
    } catch (cause) {
      setFeedback({ type: "err", text: message(cause, "Failed to delete tag") });
    } finally {
      setDeleting(null);
    }
  }

  return (
    <section aria-labelledby="tags-heading" className="overflow-hidden rounded-md border border-[#242927] bg-[#131615]">
      <div className="flex items-center justify-between border-b border-[#242927] px-5 py-3.5">
        <h2 id="tags-heading" className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">
          Virtual Tags ({tags.length})
        </h2>
        <button type="button" onClick={() => void load()} className="cursor-pointer font-mono text-[11px] text-[#f59e0b] hover:underline">
          Refresh
        </button>
      </div>

      <div className="space-y-3 border-b border-[#242927] p-5">
        {!loading && !loadError && !hasKeepForever && (
          <button type="button" onClick={() => void create(KEEP_FOREVER, "#10b981")} disabled={submitting}
            className="w-full cursor-pointer rounded border border-[#10b981] bg-[#10b981]/10 py-2.5 font-mono text-xs font-semibold uppercase tracking-wider text-[#10b981] transition-colors hover:bg-[#10b981]/20 disabled:cursor-not-allowed disabled:opacity-40">
            + Add #keep-forever
          </button>
        )}
        <form onSubmit={(event) => { event.preventDefault(); void create(name, color); }} className="space-y-3">
          <label className="block space-y-1">
            <span className="font-mono text-[11px] uppercase text-[#8b948f]">Tag Name *</span>
            <input required value={name} onChange={(event) => setName(event.target.value)} placeholder="#archive-2024"
              className="w-full rounded border border-[#242927] bg-[#0b0d0c] px-3 py-2 font-mono text-xs text-[#f3f2ed] placeholder:text-[#8b948f] focus:border-[#f59e0b] focus:outline-none" />
          </label>
          <fieldset>
            <legend className="mb-1.5 font-mono text-[11px] uppercase text-[#8b948f]">Color</legend>
            <div className="flex flex-wrap gap-2">
              {SWATCHES.map((swatch) => (
                <button key={swatch.value} type="button" onClick={() => setColor(swatch.value)}
                  aria-pressed={color === swatch.value} aria-label={swatch.label} title={swatch.label}
                  className={`h-7 w-7 cursor-pointer rounded-full border-2 transition-transform ${color === swatch.value ? "scale-110 border-[#f3f2ed]" : "border-[#242927] hover:border-[#8b948f]"}`}
                  style={{ backgroundColor: swatch.value }} />
              ))}
            </div>
          </fieldset>
          {feedback && (
            <p role={feedback.type === "err" ? "alert" : "status"}
              className={`rounded border px-3 py-2 font-mono text-xs ${feedback.type === "ok" ? "border-[#10b981]/40 bg-[#10b981]/10 text-[#10b981]" : "border-[#ef4444]/40 bg-[#ef4444]/10 text-[#ef4444]"}`}>
              {feedback.text}
            </p>
          )}
          <button type="submit" disabled={submitting || !name.trim()}
            className="w-full cursor-pointer rounded border border-[#f59e0b]/60 py-2 font-mono text-xs font-semibold uppercase tracking-wider text-[#f59e0b] transition-colors hover:bg-[#f59e0b]/10 disabled:cursor-not-allowed disabled:opacity-40">
            {submitting ? "Saving…" : "Create Tag"}
          </button>
        </form>
      </div>

      {loadError ? (
        <p role="alert" className="p-5 font-mono text-xs text-[#ef4444]">Unable to query /api/v1/tags ({loadError}).</p>
      ) : loading ? (
        <p role="status" className="p-5 font-mono text-xs text-[#8b948f]">Loading tags…</p>
      ) : tags.length === 0 ? (
        <p className="p-6 text-center font-mono text-xs text-[#8b948f]">No tags yet.</p>
      ) : (
        <ul className="max-h-80 divide-y divide-[#242927] overflow-y-auto">
          {tags.map((tag) => {
            const keep = isKeepForever(tag.name);
            return (
              <li key={tag.id} className={`flex items-center justify-between gap-3 px-5 py-2.5 ${keep ? "bg-[#10b981]/5" : ""}`}>
                <div className="flex min-w-0 items-center gap-2 font-mono text-xs">
                  <span aria-hidden="true" className="h-2.5 w-2.5 shrink-0 rounded-full" style={{ backgroundColor: tagColor(tag.color) }} />
                  <span className={`break-all ${keep ? "font-semibold text-[#10b981]" : "text-[#f3f2ed]"}`}>{tag.name}</span>
                  {keep && (
                    <span className="shrink-0 rounded border border-[#10b981]/40 px-1.5 py-0.5 text-[10px] uppercase text-[#10b981]">
                      Remediation Shield
                    </span>
                  )}
                </div>
                <button type="button" onClick={() => void remove(tag)} disabled={deleting !== null}
                  className="shrink-0 cursor-pointer rounded border border-[#242927] px-2.5 py-1 font-mono text-[11px] text-[#8b948f] transition-colors hover:border-[#ef4444] hover:text-[#ef4444] disabled:cursor-not-allowed disabled:opacity-40">
                  {deleting === tag.id ? "Deleting…" : "Delete"}
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
