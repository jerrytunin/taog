"use client";

import type { SSEConnectionState, TaogEventEntry } from "@/lib/sse";

const SUMMARY_LIMIT = 140;

const statusStyles: Record<SSEConnectionState, string> = {
  connected: "border-[#10b981]/40 bg-[#10b981]/10 text-[#10b981]",
  connecting: "border-[#f59e0b]/40 bg-[#f59e0b]/10 text-[#f59e0b]",
  disconnected: "border-[#ef4444]/40 bg-[#ef4444]/10 text-[#ef4444]",
};

const eventTone = (name: string) => {
  if (name.startsWith("bitrot_detected")) return "text-[#ef4444]";
  if (name.endsWith("_complete") || name === "bitrot_healed") return "text-[#10b981]";
  if (name === "scan_progress") return "text-[#06b6d4]";
  return "text-[#f59e0b]";
};

function summarize(payload: unknown) {
  if (payload === undefined || payload === null || payload === "") return "—";
  const text = typeof payload === "string" ? payload : JSON.stringify(payload);
  return text.length > SUMMARY_LIMIT ? `${text.slice(0, SUMMARY_LIMIT)}…` : text;
}

export function LiveEventFeed({ status, events, onClear }: {
  status: SSEConnectionState;
  events: TaogEventEntry[];
  onClear: () => void;
}) {
  return (
    <section aria-label="Live SSE activity stream" className="flex flex-col overflow-hidden rounded-md border border-[#242927] bg-[#131615]">
      <div className="flex items-center justify-between gap-2 border-b border-[#242927] px-5 py-3.5">
        <h2 className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">Live SSE Activity</h2>
        <div className="flex items-center gap-2 font-mono text-[11px]">
          <span className={`rounded border px-2 py-0.5 uppercase ${statusStyles[status]}`}>{status}</span>
          <button type="button" onClick={onClear} disabled={events.length === 0}
            className="cursor-pointer rounded border border-[#242927] px-2 py-0.5 text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed] disabled:cursor-not-allowed disabled:opacity-40">
            Clear
          </button>
        </div>
      </div>
      {events.length === 0 ? (
        <p className="p-5 font-mono text-xs text-[#8b948f]">
          {status === "connected" ? "Listening on /api/v1/events — trigger a scan, scrub or remediation to see activity." : "Waiting for the event stream…"}
        </p>
      ) : (
        <ol aria-live="polite" className="max-h-80 divide-y divide-[#242927] overflow-y-auto">
          {events.map((entry) => (
            <li key={entry.id} className="px-5 py-2 font-mono text-[11px]">
              <div className="flex items-center justify-between gap-2">
                <span className={eventTone(entry.event)}>{entry.event}</span>
                <time dateTime={entry.timestamp} className="tabular-nums text-[#8b948f]">
                  {new Date(entry.timestamp).toLocaleTimeString()}
                </time>
              </div>
              <p className="mt-0.5 break-all text-[#8b948f]">{summarize(entry.payload)}</p>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
