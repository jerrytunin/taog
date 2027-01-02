"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useMemo, useState } from "react";
import {
  cancelJob,
  cancelScan,
  fetchHealth,
  fetchSources,
  formatBytes,
  getStoredApiKey,
  jobKindLabel,
  setStoredApiKey,
  type HealthResponse,
  type SourceItem,
} from "@/lib/api";
import { TaogEventsProvider, useTaogEvents } from "@/lib/sse";

const NAV_TABS = [
  { href: "/", label: "Search", code: "01" },
  { href: "/treemap", label: "Treemap", code: "02" },
  { href: "/duplicates", label: "Duplicates", code: "03" },
  { href: "/media", label: "Media", code: "04" },
  { href: "/integrity", label: "Integrity", code: "05" },
  { href: "/sources", label: "Sources", code: "06" },
];

function TaogHornMark() {
  return (
    <svg
      width="28"
      height="28"
      viewBox="0 0 32 32"
      fill="none"
      aria-hidden="true"
      className="shrink-0"
    >
      <rect x="1" y="1" width="30" height="30" rx="5" fill="#131615" stroke="#242927" />
      <path
        d="M8 10L11 6L16 12L21 6L24 10L20 18L16 25L12 18L8 10Z"
        stroke="#f59e0b"
        strokeWidth="2"
        strokeLinejoin="round"
      />
      <circle cx="16" cy="16" r="2" fill="#10b981" />
    </svg>
  );
}

function AppShellInner({ children }: { children: React.ReactNode }) {
  const { status, activeScans, activeJobs } = useTaogEvents({ maxEntries: 0 });
  const scans = Object.values(activeScans);
  const engineJobs = Object.values(activeJobs).filter((j) => j.kind !== "scan");
  const pathname = usePathname();
  const [health, setHealth] = useState<HealthResponse | null>(null);
  const [offline, setOffline] = useState(false);
  const [sources, setSources] = useState<SourceItem[]>([]);
  const [keyOpen, setKeyOpen] = useState(false);
  const [keyInput, setKeyInput] = useState("");
  const [hasKey, setHasKey] = useState(false);

  const sourceNames = useMemo(
    () => new Map(sources.map((s) => [s.id, s.name])),
    [sources],
  );

  useEffect(() => {
    const stored = getStoredApiKey();
    setKeyInput(stored);
    setHasKey(stored.length > 0);
  }, []);

  useEffect(() => {
    let active = true;
    const load = () => {
      fetchHealth()
        .then((res) => {
          if (!active) return;
          setHealth(res);
          setOffline(false);
        })
        .catch(() => {
          if (!active) return;
          setOffline(true);
        });
    };
    load();
    fetchSources()
      .then((res) => { if (active) setSources(res.sources); })
      .catch(() => {});
    const timer = setInterval(load, 15000);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, []);

  function saveApiKey() {
    setStoredApiKey(keyInput);
    const trimmed = keyInput.trim();
    setKeyInput(trimmed);
    setHasKey(trimmed.length > 0);
    setKeyOpen(false);
  }

  function clearApiKey() {
    setStoredApiKey("");
    setKeyInput("");
    setHasKey(false);
    setKeyOpen(false);
  }

  return (
    <div className="min-h-screen bg-[#0b0d0c] text-[#f3f2ed] flex flex-col">
      <header className="border-b border-[#242927] bg-[#131615]">
        <div className="max-w-7xl mx-auto px-4 sm:px-6 h-14 flex items-center justify-between gap-4">
          <Link href="/" className="flex items-center gap-3 group">
            <TaogHornMark />
            <div className="flex items-baseline gap-2">
              <span className="font-mono text-base font-semibold tracking-wider uppercase text-[#f3f2ed] group-hover:text-[#f59e0b] transition-colors">
                taog
              </span>
              <span className="hidden sm:inline font-mono text-[11px] uppercase tracking-widest text-[#8b948f]">
                storage intelligence
              </span>
            </div>
          </Link>

          <div className="flex items-center gap-3 font-mono text-xs tabular-nums">
            <span className="hidden md:inline text-[#8b948f]">
              {health ? `v${health.version}` : "API :8115"}
            </span>
            {health?.auth_required && (
              <div className="relative">
                <button
                  type="button"
                  onClick={() => setKeyOpen((open) => !open)}
                  className={`cursor-pointer whitespace-nowrap rounded border px-2 py-1 transition-colors ${
                    hasKey ? "border-[#10b981]/50 text-[#10b981]" : "border-[#f59e0b]/60 text-[#f59e0b]"
                  }`}
                >
                  {hasKey ? "API Key Set" : "API Key"}
                </button>
                {keyOpen && (
                  <div className="absolute right-0 top-9 z-40 flex items-center gap-1.5 rounded border border-[#242927] bg-[#131615] p-2 shadow-xl">
                    <input
                      type="password"
                      aria-label="Taog API Key"
                      value={keyInput}
                      onChange={(e) => setKeyInput(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") saveApiKey();
                        if (e.key === "Escape") setKeyOpen(false);
                      }}
                      placeholder="TAOG_API_KEY"
                      className="w-40 rounded border border-[#242927] bg-[#0b0d0c] px-2 py-1 text-xs text-[#f3f2ed] placeholder:text-[#8b948f] focus:border-[#f59e0b] focus:outline-none"
                    />
                    <button
                      type="button"
                      onClick={saveApiKey}
                      className="cursor-pointer rounded bg-[#f59e0b] px-2 py-1 text-[11px] font-semibold text-[#0b0d0c]"
                    >
                      Save
                    </button>
                    {hasKey && (
                      <button
                        type="button"
                        onClick={clearApiKey}
                        className="cursor-pointer rounded border border-[#242927] px-2 py-1 text-[11px] text-[#8b948f] hover:border-[#ef4444] hover:text-[#ef4444]"
                      >
                        Clear
                      </button>
                    )}
                  </div>
                )}
              </div>
            )}
            <span
              className={`inline-flex items-center gap-2 px-2.5 py-1 rounded border ${
                offline
                  ? "border-[#ef4444]/40 bg-[#ef4444]/10 text-[#ef4444]"
                  : health
                    ? "border-[#10b981]/40 bg-[#10b981]/10 text-[#10b981]"
                    : "border-[#242927] bg-[#0b0d0c] text-[#8b948f]"
              }`}
            >
              <span
                className={`h-1.5 w-1.5 rounded-full ${
                  offline
                    ? "bg-[#ef4444]"
                    : health
                      ? "bg-[#10b981]"
                      : "bg-[#f59e0b]"
                }`}
              />
              {offline
                ? "BACKEND OFFLINE"
                : health
                  ? `SQLITE ${health.db.toUpperCase()} · OK`
                  : "CONNECTING"}
            </span>
            <span className={`whitespace-nowrap rounded border px-2 py-1 ${
              status === "connected" ? "border-[#10b981]/40 text-[#10b981]" :
              status === "connecting" ? "border-[#f59e0b]/40 text-[#f59e0b]" :
              "border-[#ef4444]/40 text-[#ef4444]"
            }`}>
              {status === "connected" ? "SSE LIVE" : status === "connecting" ? "SSE WAIT" : "SSE OFF"}
            </span>
          </div>
        </div>

        <nav
          aria-label="Primary studio tabs"
          className="border-t border-[#242927] bg-[#0b0d0c]"
        >
          <div className="max-w-7xl mx-auto px-4 sm:px-6 flex items-center gap-1 overflow-x-auto">
            {NAV_TABS.map((tab) => {
              const isActive =
                tab.href === "/"
                  ? pathname === "/"
                  : pathname.startsWith(tab.href);
              return (
                <Link
                  key={tab.href}
                  href={tab.href}
                  aria-current={isActive ? "page" : undefined}
                  className={`flex items-center gap-2 px-3.5 py-2.5 text-xs font-mono uppercase tracking-wider border-b-2 transition-colors whitespace-nowrap ${
                    isActive
                      ? "border-[#f59e0b] text-[#f3f2ed] bg-[#131615]"
                      : "border-transparent text-[#8b948f] hover:text-[#f3f2ed] hover:bg-[#131615]/60"
                  }`}
                >
                  <span className="text-[10px] text-[#f59e0b]/80">
                    {tab.code}
                  </span>
                  <span>{tab.label}</span>
                </Link>
              );
            })}
          </div>
        </nav>
        {(scans.length > 0 || engineJobs.length > 0) && (
          <section aria-label="Active background jobs" className="border-t border-[#242927] bg-[#0b0d0c]/80">
            <div className="mx-auto max-w-7xl space-y-1.5 px-4 py-2 sm:px-6">
              {scans.map((scan) => (
                <div key={`scan-${scan.source_id}`} className="flex flex-wrap items-center gap-x-4 gap-y-1 font-mono text-xs tabular-nums">
                  <span className="text-[#f59e0b]">Scanning {sourceNames.get(scan.source_id) ?? `source ${scan.source_id}`}</span>
                  <span>{scan.files_visited.toLocaleString()} visited</span>
                  <span className="text-[#10b981]">{scan.files_indexed.toLocaleString()} indexed</span>
                  <span className="text-[#06b6d4]">{formatBytes(scan.bytes_visited)}</span>
                  <span className="min-w-0 flex-1 truncate text-[#8b948f]" title={scan.current_path}>{scan.current_path}</span>
                  <button
                    type="button"
                    onClick={() => void cancelScan(scan.source_id).catch(() => {})}
                    className="cursor-pointer rounded border border-[#ef4444]/50 px-2 py-0.5 text-[11px] text-[#ef4444] hover:bg-[#ef4444]/10"
                  >
                    Cancel
                  </button>
                </div>
              ))}
              {engineJobs.map((job) => (
                <div key={`job-${job.id}`} className="flex flex-wrap items-center gap-x-4 gap-y-1 font-mono text-xs">
                  <span className="text-[#06b6d4]">{jobKindLabel(job.kind)}</span>
                  <span className="text-[#8b948f]">
                    {job.source_id > 0 ? (sourceNames.get(job.source_id) ?? `source ${job.source_id}`) : "all sources"}
                  </span>
                  <span className="text-[#f59e0b]">running…</span>
                  <button
                    type="button"
                    onClick={() => void cancelJob(job.id).catch(() => {})}
                    className="ml-auto cursor-pointer rounded border border-[#ef4444]/50 px-2 py-0.5 text-[11px] text-[#ef4444] hover:bg-[#ef4444]/10"
                  >
                    Cancel
                  </button>
                </div>
              ))}
            </div>
          </section>
        )}
      </header>

      <main className="flex-1 max-w-7xl w-full mx-auto px-4 sm:px-6 py-6">
        {children}
      </main>

      <footer className="border-t border-[#242927] bg-[#131615]/60 py-3 px-4 sm:px-6">
        <div className="max-w-7xl mx-auto flex flex-wrap items-center justify-between gap-2 font-mono text-[11px] text-[#8b948f]">
          <span>TAOG // GO + SQLITE WAL/FTS5 + BLAKE3</span>
          <span>MCP POST /mcp · SSE /api/v1/events</span>
        </div>
      </footer>
    </div>
  );
}

export function AppShell({ children }: { children: React.ReactNode }) {
  return (
    <TaogEventsProvider>
      <AppShellInner>{children}</AppShellInner>
    </TaogEventsProvider>
  );
}
