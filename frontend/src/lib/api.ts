export const API_BASE =
  process.env.NEXT_PUBLIC_API_URL || "http://localhost:8115";

export interface HealthResponse {
  status: string;
  service: string;
  version: string;
  db: string;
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

async function requestJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.headers ?? {}),
    },
    cache: "no-store",
  });

  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const message =
      typeof data?.error === "string" ? data.error : `HTTP ${res.status}`;
    throw new Error(message);
  }
  return data as T;
}

export function fetchHealth(): Promise<HealthResponse> {
  return requestJSON<HealthResponse>("/api/v1/health");
}

export function fetchStats(): Promise<StatsResponse> {
  return requestJSON<StatsResponse>("/api/v1/stats");
}

export function fetchSources(): Promise<{ sources: SourceItem[] }> {
  return requestJSON<{ sources: SourceItem[] }>("/api/v1/sources");
}

export function createSource(payload: CreateSourcePayload): Promise<SourceItem> {
  return requestJSON<SourceItem>("/api/v1/sources", {
    method: "POST",
    body: JSON.stringify(payload),
  });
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
