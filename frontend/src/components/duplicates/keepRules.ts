import type { ExactGroup, FileRecord } from "@/lib/api";

export type KeepRule = "newest" | "oldest" | "shortest";

export const keepRules: { rule: KeepRule; label: string }[] = [
  { rule: "newest", label: "Keep Newest" },
  { rule: "oldest", label: "Keep Oldest" },
  { rule: "shortest", label: "Keep Shortest Path" },
];

export interface GroupSelection {
  keepId: number;
  targetIds: number[];
}

/** Mirrors the backend's same-inode guard: hardlinks of the keep file can never be targets. */
export function sharesInode(a: FileRecord, b: FileRecord): boolean {
  return a.inode > 0 && a.device_id === b.device_id && a.inode === b.inode;
}

export function groupFiles(group: ExactGroup): FileRecord[] {
  return group.files ?? [];
}

export function pickKeep(files: FileRecord[], rule: KeepRule): FileRecord | undefined {
  if (files.length === 0) return undefined;
  const sorted = [...files].sort((a, b) => {
    if (rule === "newest") return b.mtime_ns - a.mtime_ns || a.id - b.id;
    if (rule === "oldest") return a.mtime_ns - b.mtime_ns || a.id - b.id;
    return a.rel_path.length - b.rel_path.length || a.rel_path.localeCompare(b.rel_path) || a.id - b.id;
  });
  return sorted[0];
}

/** Files that may be remediated against the given keep file. */
export function eligibleTargets(files: FileRecord[], keep: FileRecord): FileRecord[] {
  return files.filter((file) => file.id !== keep.id && !sharesInode(file, keep));
}

export function applyRule(group: ExactGroup, rule: KeepRule): GroupSelection | undefined {
  const files = groupFiles(group);
  const keep = pickKeep(files, rule);
  if (!keep) return undefined;
  return { keepId: keep.id, targetIds: eligibleTargets(files, keep).map((file) => file.id) };
}

/** Validates a stored selection against the group's current files, falling back to an empty default. */
export function resolveSelection(group: ExactGroup, stored: GroupSelection | undefined): GroupSelection | undefined {
  const files = groupFiles(group);
  const keep = files.find((file) => file.id === stored?.keepId) ?? pickKeep(files, "oldest");
  if (!keep) return undefined;
  const allowed = new Set(eligibleTargets(files, keep).map((file) => file.id));
  const targetIds = stored && stored.keepId === keep.id ? stored.targetIds.filter((id) => allowed.has(id)) : [];
  return { keepId: keep.id, targetIds };
}
