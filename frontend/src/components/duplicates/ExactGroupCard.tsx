"use client";

import { formatBytes, formatRelativeAge, type ExactGroup, type FileRecord } from "@/lib/api";
import { eligibleTargets, groupFiles, keepRules, sharesInode, type GroupSelection, type KeepRule } from "./keepRules";

interface ExactGroupCardProps {
  group: ExactGroup;
  selection: GroupSelection | undefined;
  sourceName: (id: number) => string;
  onSelectionChange: (selection: GroupSelection) => void;
  onApplyRule: (rule: KeepRule) => void;
  onRemediate: (keepFile: FileRecord, targets: FileRecord[]) => void;
}

function shortHash(hash: string): string {
  return hash.length > 20 ? `${hash.slice(0, 12)}…${hash.slice(-6)}` : hash;
}

export function ExactGroupCard({ group, selection, sourceName, onSelectionChange, onApplyRule, onRemediate }: ExactGroupCardProps) {
  const files = groupFiles(group);
  const keepFile = files.find((file) => file.id === selection?.keepId);
  const targetSet = new Set(selection?.targetIds ?? []);
  const targets = files.filter((file) => targetSet.has(file.id));
  const radioName = `keep-${group.blake3_hash}`;

  function chooseKeep(file: FileRecord) {
    const allowed = new Set(eligibleTargets(files, file).map((candidate) => candidate.id));
    onSelectionChange({ keepId: file.id, targetIds: (selection?.targetIds ?? []).filter((id) => allowed.has(id)) });
  }

  function toggleTarget(file: FileRecord, checked: boolean) {
    if (!selection) return;
    const next = new Set(selection.targetIds);
    if (checked) next.add(file.id);
    else next.delete(file.id);
    onSelectionChange({ keepId: selection.keepId, targetIds: files.filter((f) => next.has(f.id)).map((f) => f.id) });
  }

  return (
    <article
      className={`overflow-hidden rounded-md border bg-[#131615] ${group.already_hardlinked ? "border-[#10b981]/40" : "border-[#242927]"}`}
      aria-label={`Duplicate group ${shortHash(group.blake3_hash)}`}
    >
      <header className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-[#242927] px-4 py-3">
        <span className="font-mono text-xs text-[#f3f2ed]" title={group.blake3_hash}>
          <span className="text-[#8b948f]">blake3:</span>{shortHash(group.blake3_hash)}
        </span>
        <span className="font-mono text-xs text-[#8b948f]">{formatBytes(group.size_bytes)} each</span>
        <span className="font-mono text-xs text-[#8b948f]">
          <span className="text-[#06b6d4]">{group.physical_copies}</span> physical ·{" "}
          <span className="text-[#06b6d4]">{group.hardlink_count}</span> hardlinked · {files.length} paths
        </span>
        {group.already_hardlinked ? (
          <span className="rounded border border-[#10b981]/50 bg-[#10b981]/15 px-2 py-0.5 font-mono text-[11px] font-semibold tracking-wider text-[#10b981]">
            0 B WASTED · ALREADY HARDLINKED
          </span>
        ) : (
          <span className="rounded border border-[#f59e0b]/50 bg-[#f59e0b]/10 px-2 py-0.5 font-mono text-[11px] font-semibold text-[#f59e0b]">
            {formatBytes(group.wasted_bytes)} wasted
          </span>
        )}
      </header>

      <div className="flex flex-wrap items-center gap-2 border-b border-[#242927] bg-[#0b0d0c]/60 px-4 py-2">
        <span className="font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">Auto-select</span>
        {keepRules.map(({ rule, label }) => (
          <button
            key={rule}
            type="button"
            onClick={() => onApplyRule(rule)}
            className="rounded border border-[#242927] px-2 py-1 font-mono text-[11px] text-[#f3f2ed] hover:border-[#06b6d4] hover:text-[#06b6d4]"
          >
            {label}
          </button>
        ))}
        <button
          type="button"
          disabled={!keepFile || targets.length === 0}
          onClick={() => keepFile && onRemediate(keepFile, targets)}
          className="ml-auto rounded border border-[#f59e0b] bg-[#f59e0b] px-3 py-1 text-xs font-semibold text-[#0b0d0c] hover:bg-[#f59e0b]/85 disabled:cursor-not-allowed disabled:border-[#242927] disabled:bg-transparent disabled:text-[#8b948f]"
        >
          Remediate Selected ({targets.length})
        </button>
      </div>

      <div className="overflow-x-auto">
        <table className="w-full text-left text-sm">
          <thead className="font-mono text-[10px] uppercase tracking-wider text-[#8b948f]">
            <tr>
              <th scope="col" className="w-14 px-4 py-2">Keep</th>
              <th scope="col" className="w-16 px-2 py-2">Target</th>
              <th scope="col" className="px-2 py-2">Path</th>
              <th scope="col" className="px-2 py-2">dev:inode</th>
              <th scope="col" className="px-2 py-2 text-right">Size</th>
              <th scope="col" className="px-4 py-2 text-right">Modified</th>
            </tr>
          </thead>
          <tbody>
            {files.map((file) => {
              const isKeep = file.id === keepFile?.id;
              const linkedToKeep = !isKeep && !!keepFile && sharesInode(file, keepFile);
              const disabledReason = isKeep
                ? "This is the keep file"
                : linkedToKeep
                  ? "Same device and inode as the keep file (hardlink). Remediating it reclaims nothing, and the backend refuses it."
                  : !keepFile
                    ? "Choose a keep file first"
                    : undefined;
              const checkboxId = `target-${group.blake3_hash}-${file.id}`;
              return (
                <tr
                  key={file.id}
                  className={`border-t border-[#242927] ${isKeep ? "bg-[#10b981]/5" : targetSet.has(file.id) ? "bg-[#f59e0b]/5" : ""}`}
                >
                  <td className="px-4 py-2">
                    <input
                      type="radio"
                      name={radioName}
                      checked={isKeep}
                      onChange={() => chooseKeep(file)}
                      aria-label={`Keep ${file.rel_path}`}
                      className="accent-[#10b981]"
                    />
                  </td>
                  <td className="px-2 py-2">
                    <span title={disabledReason} className="inline-flex">
                      <input
                        id={checkboxId}
                        type="checkbox"
                        checked={targetSet.has(file.id)}
                        disabled={!!disabledReason}
                        onChange={(event) => toggleTarget(file, event.target.checked)}
                        aria-label={`Target ${file.rel_path}`}
                        aria-describedby={linkedToKeep ? `${checkboxId}-why` : undefined}
                        className="accent-[#f59e0b] disabled:cursor-not-allowed disabled:opacity-40"
                      />
                    </span>
                  </td>
                  <td className="px-2 py-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="break-all font-mono text-xs text-[#f3f2ed]">{file.rel_path}</span>
                      <span className="rounded bg-[#242927] px-1.5 py-0.5 font-mono text-[10px] text-[#8b948f]">{sourceName(file.source_id)}</span>
                      {isKeep && <span className="rounded bg-[#10b981]/15 px-1.5 py-0.5 font-mono text-[10px] text-[#10b981]">KEEP</span>}
                      {linkedToKeep && (
                        <span id={`${checkboxId}-why`} className="rounded bg-[#06b6d4]/15 px-1.5 py-0.5 font-mono text-[10px] text-[#06b6d4]">
                          HARDLINK OF KEEP
                        </span>
                      )}
                    </div>
                  </td>
                  <td className="whitespace-nowrap px-2 py-2 font-mono text-xs text-[#8b948f]">{file.device_id}:{file.inode}</td>
                  <td className="whitespace-nowrap px-2 py-2 text-right font-mono text-xs tabular-nums">{formatBytes(file.size_bytes)}</td>
                  <td className="whitespace-nowrap px-4 py-2 text-right font-mono text-xs text-[#8b948f]">{formatRelativeAge(file.mtime_ns)}</td>
                </tr>
              );
            })}
            {files.length === 0 && (
              <tr><td colSpan={6} className="px-4 py-3 text-center text-xs text-[#8b948f]">File details unavailable for this group.</td></tr>
            )}
          </tbody>
        </table>
      </div>
    </article>
  );
}
