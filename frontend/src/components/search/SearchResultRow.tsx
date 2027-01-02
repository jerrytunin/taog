"use client";

import { useState } from "react";
import { formatBytes, thumbUrl, type FileRecord } from "@/lib/api";
import { FileTagManager } from "./FileTagManager";

const EXCERPT_LIMIT = 180;

function excerpt(text: string) {
  const clean = text.replace(/\s+/g, " ").trim();
  if (clean.length <= EXCERPT_LIMIT) return clean;
  const cut = clean.slice(0, EXCERPT_LIMIT);
  const lastSpace = cut.lastIndexOf(" ");
  return `${(lastSpace > EXCERPT_LIMIT * 0.6 ? cut.slice(0, lastSpace) : cut).trimEnd()}…`;
}

function ResultThumb({ file }: { file: FileRecord }) {
  const [failed, setFailed] = useState(false);
  const src = thumbUrl(file.thumb_path);
  const label = (file.ext || "file").replace(/^\./, "").slice(0, 5).toUpperCase() || "FILE";
  if (src && !failed) {
    return (
      // eslint-disable-next-line @next/next/no-img-element -- thumbnails are served by the Go API, not next/image.
      <img src={src} alt="" loading="lazy" onError={() => setFailed(true)}
        className="h-14 w-14 shrink-0 rounded border border-[#242927] bg-[#0b0d0c] object-cover" />
    );
  }
  return (
    <div aria-hidden="true"
      className="flex h-14 w-14 shrink-0 items-center justify-center rounded border border-[#242927] bg-[#0b0d0c] font-mono text-[10px] font-semibold tracking-wider text-[#8b948f]">
      {label}
    </div>
  );
}

export function SearchResultRow({
  file,
  sourceLabel,
  onInspect,
  onQuarantine,
}: {
  file: FileRecord;
  sourceLabel?: string;
  onInspect: (file: FileRecord) => void;
  onQuarantine: (file: FileRecord) => void;
}) {
  const [tagsOpen, setTagsOpen] = useState(false);
  const text = file.extracted_text ? excerpt(file.extracted_text) : "";

  return (
    <li className="px-4 py-3 hover:bg-[#0b0d0c]/50">
      <div className="flex gap-3">
        <ResultThumb file={file} />
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => onInspect(file)}
              className="cursor-pointer break-all text-left text-sm font-medium text-[#f3f2ed] hover:text-[#f59e0b] hover:underline"
            >
              {file.filename}
            </button>
            {file.is_corrupt && (
              <span className="rounded border border-[#ef4444]/40 bg-[#ef4444]/10 px-1.5 py-0.5 font-mono text-[10px] uppercase text-[#ef4444]">Corrupt</span>
            )}
            {file.ext_mismatch && (
              <span className="rounded border border-[#f59e0b]/40 bg-[#f59e0b]/10 px-1.5 py-0.5 font-mono text-[10px] uppercase text-[#f59e0b]">Ext Mismatch</span>
            )}
          </div>
          <p className="break-all font-mono text-[11px] text-[#8b948f]">{file.rel_path}</p>
          <p className="flex flex-wrap gap-x-3 gap-y-0.5 font-mono text-[11px] tabular-nums text-[#8b948f]">
            <span className="text-[#f3f2ed]">{formatBytes(file.size_bytes)}</span>
            <span>{file.magic_mime || file.ext || "unknown type"}</span>
            <span>{sourceLabel || `src ${file.source_id}`}</span>
            {file.blake3_hash && <span title={file.blake3_hash} className="text-[#06b6d4]">b3:{file.blake3_hash.slice(0, 12)}</span>}
          </p>
          {text && <p className="text-xs leading-relaxed text-[#8b948f]">&ldquo;{text}&rdquo;</p>}
        </div>
        <div className="flex shrink-0 flex-col items-end gap-1.5 font-mono text-[11px]">
          <button type="button" onClick={() => onInspect(file)}
            className="cursor-pointer rounded border border-[#242927] px-2.5 py-1 text-[#8b948f] transition-colors hover:border-[#06b6d4] hover:text-[#06b6d4]">
            Inspect
          </button>
          <button type="button" onClick={() => setTagsOpen((open) => !open)} aria-expanded={tagsOpen}
            className={`cursor-pointer rounded border px-2.5 py-1 transition-colors ${tagsOpen ? "border-[#06b6d4] text-[#06b6d4]" : "border-[#242927] text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed]"}`}>
            Tags
          </button>
          <button type="button" onClick={() => onQuarantine(file)}
            className="cursor-pointer rounded border border-[#242927] px-2.5 py-1 text-[#8b948f] transition-colors hover:border-[#f59e0b] hover:text-[#f59e0b]">
            Quarantine…
          </button>
        </div>
      </div>
      {tagsOpen && <FileTagManager fileId={file.id} />}
    </li>
  );
}
