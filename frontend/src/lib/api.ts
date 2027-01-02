export const API_BASE = (process.env.NEXT_PUBLIC_API_URL ?? "").replace(
  /\/+$/,
  "",
);

export interface HealthResponse {
  status: string;
  service: string;
  version: string;
  db: string;
  auth_required?: boolean;
}

export interface StatsResponse {
  source_count: number;
  file_count: number;
  total_bytes: number;
  protected_path_count: number;
  bitrot_open_count: number;
}

export interface SourceItem {
  id: number;
  name: string;
  host: string;
  root_path: string;
  enabled: boolean;
  io_concurrency: number;
  cron_schedule: string;
  last_scan_at: string | null;
  created_at: string;
}

export interface CreateSourcePayload {
  name: string;
  host: string;
  root_path: string;
  io_concurrency?: number;
  cron_schedule?: string;
}

export interface UpdateSourcePayload {
  name?: string;
  host?: string;
  root_path?: string;
  enabled?: boolean;
  io_concurrency?: number;
  cron_schedule?: string;
}

export interface FileRecord {
  id: number;
  source_id: number;
  rel_path: string;
  filename: string;
  ext: string;
  size_bytes: number;
  mtime_ns: number;
  device_id: number;
  inode: number;
  magic_mime: string;
  ext_mismatch: boolean;
  is_corrupt: boolean;
  partial_hash: string;
  blake3_hash: string;
  phash: number | null;
  thumb_path: string;
  extracted_text: string;
  updated_at: string;
}

export interface ScanProgressEvent {
  source_id: number;
  files_visited: number;
  bytes_visited: number;
  current_path: string;
  files_indexed: number;
  files_skipped: number;
  files_deleted: number;
  errors: number;
}

export interface TreemapNode {
  name: string;
  path: string;
  total_bytes: number;
  file_count: number;
  hot_bytes?: number;
  warm_bytes?: number;
  cold_bytes?: number;
  frozen_bytes?: number;
  dominant_tier?: string;
  children?: TreemapNode[];
}

export interface SizeBucket {
  label: string;
  min_bytes: number;
  max_bytes: number | null;
  file_count: number;
  total_bytes: number;
}

export interface SizeDistributionReport {
  buckets: SizeBucket[];
  total_bytes: number;
  total_files: number;
  largest_files: FileRecord[];
}

export interface CategoryBucket {
  category: string;
  file_count: number;
  total_bytes: number;
}

export interface ExtensionBucket {
  ext: string;
  category: string;
  file_count: number;
  total_bytes: number;
}

export interface FileTypeReport {
  categories: CategoryBucket[];
  extensions: ExtensionBucket[];
  total_bytes: number;
  total_files: number;
}

export interface DirectoryFilesResponse {
  files: FileRecord[];
  total: number;
}

export interface GrowthDelta {
  dir_path: string;
  window: string;
  delta_bytes: number;
  delta_files: number;
}

export interface TierBucket {
  tier: string;
  file_count: number;
  total_bytes: number;
}

export interface TierReport {
  buckets: TierBucket[];
  total_bytes: number;
  total_files: number;
}

export interface DuplicateGroup {
  blake3_hash: string;
  size_bytes: number;
  wasted_bytes: number;
  file_ids: number[];
}

export interface ExactGroup extends DuplicateGroup {
  physical_copies: number;
  hardlink_count: number;
  already_hardlinked: boolean;
  files: FileRecord[];
}

export interface ExactReport {
  groups: ExactGroup[];
  total_wasted_bytes: number;
  hardlink_only_groups: number;
  stage1_candidates: number;
  stage2_hashed: number;
  stage3_hashed: number;
  stage3_hardlink_reused: number;
}

export interface FolderCloneMember {
  source_id: number;
  dir_path: string;
}

export interface FolderCloneGroup {
  merkle_hash: string;
  file_count: number;
  total_bytes: number;
  members: FolderCloneMember[];
}

export interface SubsetFolderClone {
  primary_dir: string;
  matched_dir: string;
  primary_source_id: number;
  matched_source_id: number;
  shared_bytes: number;
  total_bytes: number;
  overlap_ratio: number;
  shared_files: number;
}

export interface PerceptualCluster {
  media_type: string;
  anchor_file_id: number;
  hamming_distance: number;
  file_ids: number[];
}

export interface BitRotEvent {
  id: number;
  file_id: number;
  expected_blake3: string;
  actual_blake3: string;
  detected_at: string;
  healed_at: string | null;
  healed_from_file_id: number | null;
  status: string;
}

export interface ScrubReport {
  files_checked: number;
  files_healthy: number;
  files_skipped_changed: number;
  files_missing: number;
  files_unreadable: number;
  bit_rot_detected: number;
  events: BitRotEvent[];
}

export interface HealResult {
  event_id: number;
  file_id: number;
  healed_from_file_id: number;
  restored_bytes: number;
  verified_blake3: string;
}

export interface HealthIssue {
  file_id: number;
  rel_path: string;
  is_corrupt: boolean;
  ext_mismatch: boolean;
  detected_mime: string;
}

export interface ProtectedPathRecord {
  id: number;
  path_prefix: string;
  reason: string;
  created_at: string;
}

export interface TagRecord {
  id: number;
  name: string;
  color: string;
}

export interface RemediationRequest {
  mode: ActionMode;
  target_file_ids?: number[];
  target_paths?: string[];
  keep_file_id?: number;
  bitrot_event_ids?: number[];
  dry_run: boolean;
}

export interface RemediationItemResult {
  file_id?: number;
  event_id?: number;
  path?: string;
  destination?: string;
  status: RemediationItemStatus;
  bytes_reclaimed: number;
  message?: string;
  error?: string;
}

export interface RemediationReport {
  mode: ActionMode;
  dry_run: boolean;
  succeeded: number;
  skipped: number;
  failed: number;
  bytes_reclaimed: number;
  results: RemediationItemResult[];
}

export type ActionMode =
  | "quarantine"
  | "hardlink"
  | "symlink"
  | "delete"
  | "fix_extension"
  | "heal_bitrot";

export type RemediationItemStatus = "succeeded" | "planned" | "skipped" | "failed";

export interface ExactDedupResponse {
  groups: DuplicateGroup[];
  details: ExactGroup[];
  total?: number;
  total_wasted_bytes?: number;
  hardlink_only_groups?: number;
}

export interface FolderDedupResponse {
  exact_clones: FolderCloneGroup[];
  subset_clones: SubsetFolderClone[];
}

export interface MediaSimilarResponse {
  clusters: PerceptualCluster[];
  files: Record<number, FileRecord>;
  total?: number;
}

export interface MediaIndexResult {
  indexed: number;
  skipped: number;
}

export interface BitRotListResponse {
  events: BitRotEvent[];
  files: Record<number, FileRecord>;
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  const idx = Math.min(
    Math.floor(Math.log(bytes) / Math.log(1024)),
    units.length - 1,
  );
  const val = bytes / Math.pow(1024, idx);
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export const API_KEY_STORAGE = "taog_api_key";

export function getStoredApiKey(): string {
  if (typeof window === "undefined") return "";
  try {
    return window.localStorage.getItem(API_KEY_STORAGE) ?? "";
  } catch {
    return "";
  }
}

export function setStoredApiKey(key: string): void {
  if (typeof window === "undefined") return;
  try {
    const trimmed = key.trim();
    if (trimmed) window.localStorage.setItem(API_KEY_STORAGE, trimmed);
    else window.localStorage.removeItem(API_KEY_STORAGE);
  } catch {
    // Ignore storage errors in restricted browser contexts.
  }
}

type Query = Record<string, string | number | boolean | undefined>;

interface RequestOptions {
  method?: "GET" | "POST" | "PATCH" | "DELETE";
  query?: Query;
  body?: unknown;
}

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const params = new URLSearchParams();
  for (const [name, value] of Object.entries(options.query ?? {})) {
    if (value !== undefined) params.set(name, String(value));
  }
  const url = `${API_BASE}/api/v1${path}${params.size ? `?${params}` : ""}`;
  const headers: Record<string, string> = {};
  if (options.body !== undefined) headers["Content-Type"] = "application/json";
  const apiKey = getStoredApiKey();
  if (apiKey) headers["Authorization"] = `Bearer ${apiKey}`;
  const response = await fetch(url, {
    method: options.method ?? "GET",
    cache: "no-store",
    headers: Object.keys(headers).length ? headers : undefined,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
  });
  if (!response.ok) {
    const data = await response.json().catch(() => null);
    throw new Error(typeof data?.error === "string" ? data.error : `HTTP ${response.status}`);
  }
  return response.json();
}

export function fetchHealth() {
  return request<HealthResponse>("/health");
}

export function fetchStats() {
  return request<StatsResponse>("/stats");
}

export async function fetchSources() {
  const { sources } = await request<{ sources: SourceItem[] | null }>("/sources");
  return { sources: sources ?? [] };
}

export function createSource(payload: CreateSourcePayload) {
  return request<SourceItem>("/sources", { method: "POST", body: payload });
}

export function updateSource(id: number, payload: UpdateSourcePayload) {
  return request<SourceItem>(`/sources/${id}`, { method: "PATCH", body: payload });
}

export function deleteSource(id: number) {
  return request<{ deleted: boolean; id: number }>(`/sources/${id}`, { method: "DELETE" });
}

export interface JobRecord {
  id: string;
  kind: string;
  source_id: number;
  status: "running" | "completed" | "failed" | "cancelled";
  started_at: string;
  finished_at?: string;
  duration_ms?: number;
  message?: string;
  error?: string;
  result?: unknown;
}

export interface SearchOptions {
  sourceId?: number;
  ext?: string;
  mime?: string;
  scope?: "all" | "name";
  minSize?: number;
  maxSize?: number;
  limit?: number;
  offset?: number;
}

export function jobKindLabel(kind: string): string {
  switch (kind) {
    case "scan": return "Scan";
    case "dedup_exact": return "Exact BLAKE3 Dedup";
    case "dedup_folders": return "Merkle Folder Dedup";
    case "media_similar": return "Perceptual Media Hash";
    case "integrity_scrub": return "Bit-Rot Scrub";
    case "integrity_inspect": return "Health Inspector";
    default: return kind;
  }
}

export function triggerScan(sourceId: number, sync?: boolean) {
  return request<{ source_id: number; status: string; job_id?: string }>(`/sources/${sourceId}/scan`, {
    method: "POST", query: { sync },
  });
}

export function cancelScan(sourceId: number) {
  return request<{ cancelled: boolean; source_id: number; job_id: string }>(`/sources/${sourceId}/scan`, {
    method: "DELETE",
  });
}

export async function fetchJobs() {
  const { jobs } = await request<{ jobs: JobRecord[] | null }>("/jobs");
  return jobs ?? [];
}

export function cancelJob(jobId: string) {
  return request<{ cancelled: boolean; job: JobRecord }>(`/jobs/${encodeURIComponent(jobId)}`, {
    method: "DELETE",
  });
}

export function startEngineJob(path: string, sourceId?: number) {
  return request<{ job: JobRecord }>(path, {
    method: "POST",
    query: { async: true, source_id: sourceId },
  });
}

export async function searchFiles(query: string, limitOrOpts: number | SearchOptions = 50) {
  const opts: SearchOptions = typeof limitOrOpts === "number" ? { limit: limitOrOpts } : limitOrOpts;
  const trimmed = query.trim();
  const { files } = await request<{ files: FileRecord[] | null }>("/search", {
    query: {
      q: trimmed || undefined,
      scope: opts.scope && opts.scope !== "all" ? opts.scope : undefined,
      source_id: opts.sourceId,
      ext: opts.ext?.trim() || undefined,
      mime: opts.mime?.trim() || undefined,
      min_size: opts.minSize,
      max_size: opts.maxSize,
      limit: opts.limit ?? 50,
      offset: opts.offset && opts.offset > 0 ? opts.offset : undefined,
    },
  });
  return { files: files ?? [] };
}

export function fetchFile(id: number) {
  return request<FileRecord>(`/files/${id}`);
}

export function fetchTreemap(opts: { sourceId?: number; rootPath?: string; maxDepth?: number } = {}) {
  return request<TreemapNode>("/analytics/treemap", {
    query: { source_id: opts.sourceId, root_path: opts.rootPath, max_depth: opts.maxDepth },
  });
}

export async function fetchSizeDistribution(opts: {
  sourceId?: number;
  minSize?: number;
  maxSize?: number;
  topLimit?: number;
} = {}): Promise<SizeDistributionReport> {
  const report = await request<SizeDistributionReport>("/analytics/size-distribution", {
    query: {
      source_id: opts.sourceId,
      min_size: opts.minSize,
      max_size: opts.maxSize,
      top_limit: opts.topLimit,
    },
  });
  return {
    ...report,
    buckets: report.buckets ?? [],
    largest_files: report.largest_files ?? [],
  };
}

export async function fetchFileTypes(sourceId?: number, limit = 20): Promise<FileTypeReport> {
  const report = await request<FileTypeReport>("/analytics/file-types", {
    query: { source_id: sourceId, limit },
  });
  return {
    ...report,
    categories: report.categories ?? [],
    extensions: report.extensions ?? [],
  };
}

export async function fetchDirectoryFiles(opts: {
  sourceId?: number;
  dirPath: string;
  limit?: number;
}): Promise<DirectoryFilesResponse> {
  const result = await request<DirectoryFilesResponse>("/analytics/dir-files", {
    query: { source_id: opts.sourceId, dir_path: opts.dirPath, limit: opts.limit },
  });
  return { files: result.files ?? [], total: result.total ?? 0 };
}

export function captureSnapshots(sourceId?: number) {
  return request<{ snapshots: number }>("/analytics/snapshots", {
    method: "POST", query: { source_id: sourceId },
  });
}

export async function fetchGrowth(window: "24h" | "7d" | "30d", sourceId?: number) {
  const rows = await request<GrowthDelta[] | null>("/analytics/growth", {
    query: { window, source_id: sourceId },
  });
  return rows ?? [];
}

export async function fetchTiers(sourceId?: number): Promise<TierReport> {
  const report = await request<TierReport>("/analytics/tiers", { query: { source_id: sourceId } });
  return { ...report, buckets: report.buckets ?? [] };
}

export async function runExactDedup(sourceId?: number): Promise<ExactReport> {
  const report = await request<ExactReport>("/dedup/exact/run", {
    method: "POST", query: { source_id: sourceId },
  });
  return { ...report, groups: report.groups ?? [] };
}

export async function fetchExactDedup(sourceId?: number, opts?: { limit?: number; offset?: number }): Promise<ExactDedupResponse> {
  const result = await request<ExactDedupResponse>("/dedup/exact", {
    query: { source_id: sourceId, limit: opts?.limit, offset: opts?.offset },
  });
  return {
    groups: result.groups ?? [],
    details: result.details ?? [],
    total: result.total,
    total_wasted_bytes: result.total_wasted_bytes,
    hardlink_only_groups: result.hardlink_only_groups,
  };
}

export function runFolderDedup(sourceId?: number) {
  return request<{ directories: number }>("/dedup/folders/run", {
    method: "POST", query: { source_id: sourceId },
  });
}

export async function fetchFolderDedup(minOverlap = 0.95): Promise<FolderDedupResponse> {
  const result = await request<FolderDedupResponse>("/dedup/folders", {
    query: { min_overlap: minOverlap },
  });
  return { exact_clones: result.exact_clones ?? [], subset_clones: result.subset_clones ?? [] };
}

export function runMediaSimilar(sourceId?: number) {
  return request<MediaIndexResult>("/media/similar/run", {
    method: "POST", query: { source_id: sourceId },
  });
}

export async function fetchMediaSimilar(
  type: "image" | "video" | "audio",
  maxDistance = 8,
  sourceId?: number,
  opts?: { limit?: number; offset?: number },
): Promise<MediaSimilarResponse> {
  const result = await request<MediaSimilarResponse>("/media/similar", {
    query: { type, max_distance: maxDistance, source_id: sourceId, limit: opts?.limit, offset: opts?.offset },
  });
  return { clusters: result.clusters ?? [], files: result.files ?? {}, total: result.total };
}

export async function runScrub(sourceId?: number): Promise<ScrubReport> {
  const report = await request<ScrubReport>("/integrity/scrub", {
    method: "POST", query: { source_id: sourceId },
  });
  return { ...report, events: report.events ?? [] };
}

export async function fetchBitRot(status?: "" | "open" | "healed"): Promise<BitRotListResponse> {
  const result = await request<BitRotListResponse>("/integrity/bitrot", { query: { status } });
  return { events: result.events ?? [], files: result.files ?? {} };
}

export function healBitRot(eventId: number) {
  return request<HealResult>(`/integrity/bitrot/${eventId}/heal`, { method: "POST" });
}

export async function runInspect(sourceId?: number) {
  const { issues } = await request<{ issues: HealthIssue[] | null }>("/integrity/inspect", {
    method: "POST", query: { source_id: sourceId },
  });
  return { issues: issues ?? [] };
}

export async function fetchIssues(
  opts?: number | { sourceId?: number; kind?: "all" | "mismatch" | "corrupt"; limit?: number; offset?: number },
) {
  const normalized = typeof opts === "number" ? { sourceId: opts } : (opts ?? {});
  const result = await request<{ issues: HealthIssue[] | null; total?: number }>("/integrity/issues", {
    query: {
      source_id: normalized.sourceId,
      kind: normalized.kind && normalized.kind !== "all" ? normalized.kind : undefined,
      limit: normalized.limit,
      offset: normalized.offset,
    },
  });
  const issues = result.issues ?? [];
  return { issues, total: result.total ?? issues.length };
}

export async function fetchProtectedPaths() {
  const { protected_paths } = await request<{ protected_paths: ProtectedPathRecord[] | null }>("/protected-paths");
  return { protected_paths: protected_paths ?? [] };
}

export function createProtectedPath(pathPrefix: string, reason: string) {
  return request<ProtectedPathRecord>("/protected-paths", {
    method: "POST", body: { path_prefix: pathPrefix, reason },
  });
}

export function deleteProtectedPath(id: number) {
  return request<{ deleted: boolean; id: number }>(`/protected-paths/${id}`, { method: "DELETE" });
}

export async function fetchTags() {
  const { tags } = await request<{ tags: TagRecord[] | null }>("/tags");
  return { tags: tags ?? [] };
}

export function createTag(name: string, color: string) {
  return request<TagRecord>("/tags", { method: "POST", body: { name, color } });
}

export function deleteTag(id: number) {
  return request<{ deleted: boolean; id: number }>(`/tags/${id}`, { method: "DELETE" });
}

export async function fetchFileTags(fileId: number) {
  const result = await request<{ file_id: number; tags: TagRecord[] | null }>(`/files/${fileId}/tags`);
  return { ...result, tags: result.tags ?? [] };
}

export function attachFileTag(fileId: number, tagId: number) {
  return request<{ attached: boolean; file_id: number; tag_id: number }>(`/files/${fileId}/tags`, {
    method: "POST", body: { tag_id: tagId },
  });
}

export function detachFileTag(fileId: number, tagId: number) {
  return request<{ detached: boolean; file_id: number; tag_id: number }>(`/files/${fileId}/tags/${tagId}`, {
    method: "DELETE",
  });
}

export async function executeRemediation(req: RemediationRequest): Promise<RemediationReport> {
  const report = await request<RemediationReport>("/remediate", { method: "POST", body: req });
  return { ...report, results: report.results ?? [] };
}

export function isFilmstripThumb(thumbPath: string | null | undefined): boolean {
  return Boolean(thumbPath && thumbPath.trim().toLowerCase().endsWith("_filmstrip.webp"));
}

export function thumbUrl(thumbPath: string | null | undefined) {
  const cleanPath = thumbPath?.trim().replace(/\\/g, "/").replace(/^\/+/, "");
  return cleanPath ? `${API_BASE}/api/v1/thumbs/${cleanPath}` : null;
}

export function formatDate(iso: string | null | undefined): string {
  const date = new Date(iso ?? "");
  return Number.isFinite(date.getTime()) ? date.toLocaleString() : "—";
}

export function formatRelativeAge(mtimeNsOrIso: number | string): string {
  const milliseconds = typeof mtimeNsOrIso === "number"
    ? mtimeNsOrIso / 1_000_000
    : Date.parse(mtimeNsOrIso);
  if (!Number.isFinite(milliseconds)) return "—";
  const seconds = (milliseconds - Date.now()) / 1000;
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["year", 31536000], ["month", 2592000], ["day", 86400],
    ["hour", 3600], ["minute", 60], ["second", 1],
  ];
  const [unit, size] = units.find(([, scale]) => Math.abs(seconds) >= scale) ?? ["second", 1];
  return new Intl.RelativeTimeFormat(undefined, { numeric: "auto" }).format(Math.round(seconds / size), unit);
}
