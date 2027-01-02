"use client";

import { useEffect, useState } from "react";
import { fetchFile, formatBytes, formatDate, thumbUrl, type FileRecord } from "@/lib/api";
import { FileTagManager } from "./FileTagManager";

interface FileDetailDrawerProps {
  fileId: number | null;
  sourceName?: (id: number) => string;
  onClose: () => void;
  onQuarantine: (file: FileRecord) => void;
}

export function FileDetailDrawer({ fileId, sourceName, onClose, onQuarantine }: FileDetailDrawerProps) {
  const [file, setFile] = useState<FileRecord | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState<"" | "path" | "text" | "hash">("");
  const [thumbFailed, setThumbFailed] = useState(false);

  useEffect(() => {
    if (fileId === null) return;
    let active = true;
    setLoading(true);
    setError("");
    setFile(null);
    setThumbFailed(false);
    setCopied("");
    fetchFile(fileId)
      .then((data) => { if (active) setFile(data); })
      .catch((cause) => { if (active) setError(cause instanceof Error ? cause.message : "Failed to load file details"); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [fileId]);

  useEffect(() => {
    if (fileId === null) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [fileId, onClose]);

  if (fileId === null) return null;

  async function copy(kind: "path" | "text" | "hash", value: string) {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(kind);
      window.setTimeout(() => setCopied((prev) => (prev === kind ? "" : prev)), 1500);
    } catch {
      // Clipboard API may be unavailable outside secure origins.
    }
  }

  const preview = file ? thumbUrl(file.thumb_path) : null;
  const resolvedSource = file ? (sourceName ? sourceName(file.source_id) : `source ${file.source_id}`) : "";

  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-[#0b0d0c]/75" role="dialog" aria-modal="true" aria-label="File details">
      <button type="button" aria-label="Close file details backdrop" onClick={onClose} className="flex-1 cursor-default" />
      <aside className="flex h-full w-full max-w-xl flex-col border-l border-[#242927] bg-[#131615] shadow-2xl">
        <header className="flex items-start justify-between gap-3 border-b border-[#242927] px-5 py-4">
          <div className="min-w-0">
            <p className="font-mono text-[10px] uppercase tracking-widest text-[#f59e0b]">File Inspector · #{fileId}</p>
            <h2 className="mt-0.5 break-all text-base font-semibold text-[#f3f2ed]">
              {file ? file.filename : loading ? "Loading…" : `File #${fileId}`}
            </h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="shrink-0 cursor-pointer rounded border border-[#242927] px-2.5 py-1 font-mono text-xs text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed]"
          >
            Close
          </button>
        </header>

        <div className="flex-1 space-y-5 overflow-y-auto px-5 py-4">
          {loading ? (
            <p role="status" className="font-mono text-xs text-[#8b948f]">Loading full metadata & extracted text…</p>
          ) : error ? (
            <p role="alert" className="rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-3 font-mono text-xs text-[#ef4444]">{error}</p>
          ) : file ? (
            <>
              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">Relative Path</span>
                  <button
                    type="button"
                    onClick={() => void copy("path", file.rel_path)}
                    className="cursor-pointer rounded border border-[#242927] px-2 py-0.5 font-mono text-[10px] text-[#f59e0b] hover:border-[#f59e0b]"
                  >
                    {copied === "path" ? "Copied" : "Copy Path"}
                  </button>
                </div>
                <p className="break-all rounded border border-[#242927] bg-[#0b0d0c] p-2.5 font-mono text-xs text-[#f3f2ed] select-all">
                  {file.rel_path}
                </p>
              </div>

              {preview && !thumbFailed && (
                <div className="overflow-hidden rounded border border-[#242927] bg-[#0b0d0c] p-2">
                  {/* eslint-disable-next-line @next/next/no-img-element -- served by Go API */}
                  <img
                    src={preview}
                    alt={file.filename}
                    onError={() => setThumbFailed(true)}
                    className="mx-auto max-h-60 w-auto object-contain"
                  />
                </div>
              )}

              <dl className="grid grid-cols-2 gap-3 rounded border border-[#242927] bg-[#0b0d0c]/60 p-3.5 font-mono text-xs">
                <div>
                  <dt className="text-[10px] uppercase text-[#8b948f]">Source</dt>
                  <dd className="mt-0.5 text-[#f3f2ed]">{resolvedSource}</dd>
                </div>
                <div>
                  <dt className="text-[10px] uppercase text-[#8b948f]">Size</dt>
                  <dd className="mt-0.5 tabular-nums text-[#f59e0b]">{formatBytes(file.size_bytes)}</dd>
                </div>
                <div>
                  <dt className="text-[10px] uppercase text-[#8b948f]">MIME / Ext</dt>
                  <dd className="mt-0.5 break-all text-[#f3f2ed]">{file.magic_mime || "unknown"} ({file.ext || "—"})</dd>
                </div>
                <div>
                  <dt className="text-[10px] uppercase text-[#8b948f]">Modified</dt>
                  <dd className="mt-0.5 text-[#f3f2ed]">{formatDate(new Date(file.mtime_ns / 1_000_000).toISOString())}</dd>
                </div>
                <div>
                  <dt className="text-[10px] uppercase text-[#8b948f]">Device / Inode</dt>
                  <dd className="mt-0.5 tabular-nums text-[#8b948f]">{file.device_id} / {file.inode}</dd>
                </div>
                <div>
                  <dt className="text-[10px] uppercase text-[#8b948f]">Health</dt>
                  <dd className="mt-0.5 space-x-2">
                    {file.is_corrupt && <span className="text-[#ef4444]">CORRUPT</span>}
                    {file.ext_mismatch && <span className="text-[#f59e0b]">EXT MISMATCH</span>}
                    {!file.is_corrupt && !file.ext_mismatch && <span className="text-[#10b981]">OK</span>}
                  </dd>
                </div>
                {file.blake3_hash && (
                  <div className="col-span-2">
                    <div className="flex items-center justify-between">
                      <dt className="text-[10px] uppercase text-[#8b948f]">BLAKE3</dt>
                      <button
                        type="button"
                        onClick={() => void copy("hash", file.blake3_hash)}
                        className="cursor-pointer text-[10px] text-[#06b6d4] hover:underline"
                      >
                        {copied === "hash" ? "Copied" : "Copy"}
                      </button>
                    </div>
                    <dd className="mt-0.5 break-all text-[#06b6d4] select-all">{file.blake3_hash}</dd>
                  </div>
                )}
              </dl>

              <FileTagManager fileId={file.id} />

              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                    Extracted Text ({file.extracted_text ? file.extracted_text.length.toLocaleString() : 0} chars)
                  </span>
                  {file.extracted_text && (
                    <button
                      type="button"
                      onClick={() => void copy("text", file.extracted_text)}
                      className="cursor-pointer rounded border border-[#242927] px-2 py-0.5 font-mono text-[10px] text-[#f59e0b] hover:border-[#f59e0b]"
                    >
                      {copied === "text" ? "Copied" : "Copy Text"}
                    </button>
                  )}
                </div>
                {file.extracted_text ? (
                  <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-words rounded border border-[#242927] bg-[#0b0d0c] p-3 font-mono text-[11px] leading-relaxed text-[#f3f2ed]">
                    {file.extracted_text}
                  </pre>
                ) : (
                  <p className="rounded border border-dashed border-[#242927] bg-[#0b0d0c] p-3 font-mono text-xs text-[#8b948f]">
                    No extracted text indexed for this file.
                  </p>
                )}
              </div>
            </>
          ) : null}
        </div>

        {file && (
          <footer className="flex items-center justify-end gap-2 border-t border-[#242927] px-5 py-3">
            <button
              type="button"
              onClick={() => onQuarantine(file)}
              className="cursor-pointer rounded border border-[#f59e0b]/60 px-3 py-1.5 font-mono text-xs text-[#f59e0b] hover:bg-[#f59e0b]/10"
            >
              {file.ext_mismatch ? "Remediate / Fix Extension…" : "Quarantine…"}
            </button>
          </footer>
        )}
      </aside>
    </div>
  );
}
