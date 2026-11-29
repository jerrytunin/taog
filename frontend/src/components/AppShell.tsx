"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";
import { fetchHealth, formatBytes, type HealthResponse } from "@/lib/api";

import { useTaogEvents } from "@/lib/sse";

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
      <rect
        x="1"
        y="1"
        width="30"
        height="30"
        rx="5"
        fill="#131615"
        stroke="#242927"
      />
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

export function AppShell({ children }: { children: React.ReactNode }) {
  const { status, activeScans } = useTaogEvents({ maxEntries: 0 });
  const scans = Object.values(activeScans);
  const pathname = usePathname();
  const [health, setHealth] = useState<HealthResponse | null>(null);
  const [offline, setOffline] = useState(false);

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
    const timer = setInterval(load, 15000);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, []);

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
        {scans.length > 0 && (
          <section aria-label="Active scan telemetry" className="border-t border-[#242927]">
            <div className="mx-auto max-w-7xl px-4 py-2 sm:px-6">
              {scans.map(scan => (
                <div key={scan.source_id} className="flex flex-wrap items-center gap-x-4 font-mono text-xs tabular-nums">
                  <span className="text-[#f59e0b]">Scanning source {scan.source_id}</span>
                  <span>{scan.files_visited} visited</span>
                  <span>{scan.files_indexed} indexed</span>
                  <span>{formatBytes(scan.bytes_visited)} visited</span>
                  <span className="min-w-0 truncate text-[#8b948f]" title={scan.current_path}>{scan.current_path}</span>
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
