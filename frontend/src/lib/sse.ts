"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { API_BASE, type ScanProgressEvent } from "./api";

export type SSEConnectionState = "connecting" | "connected" | "disconnected";
export interface TaogEventEntry {
  id: string;
  event: string;
  timestamp: string;
  payload: unknown;
}

const names = [
  "ready", "scan_progress", "scan_complete", "bitrot_detected",
  "scrub_complete", "bitrot_healed", "remediation_dry_run", "remediation_complete",
];

export function useTaogEvents({
  onEvent, maxEntries = 40,
}: { onEvent?: (entry: TaogEventEntry) => void; maxEntries?: number } = {}) {
  const [status, setStatus] = useState<SSEConnectionState>("connecting");
  const [events, setEvents] = useState<TaogEventEntry[]>([]);
  const [activeScans, setActiveScans] = useState<Record<number, ScanProgressEvent>>({});
  const callback = useRef(onEvent);
  const limit = useRef(maxEntries);
  useEffect(() => { callback.current = onEvent; }, [onEvent]);
  useEffect(() => {
    limit.current = Math.max(0, Math.floor(maxEntries));
    setEvents(previous => previous.length > limit.current ? previous.slice(0, limit.current) : previous);
  }, [maxEntries]);

  useEffect(() => {
    const stream = new EventSource(`${API_BASE}/api/v1/events`);
    let sequence = 0;
    stream.onopen = () => setStatus("connected");
    stream.onerror = () => {
      setStatus(stream.readyState === EventSource.CONNECTING ? "connecting" : "disconnected");
      setActiveScans({});
    };
    const receive = (message: MessageEvent<string>) => {
      let payload: unknown;
      try { payload = JSON.parse(message.data); } catch { payload = message.data; }
      const timestamp = new Date().toISOString();
      const entry = { id: `${timestamp}-${++sequence}`, event: message.type, timestamp, payload };
      if (limit.current > 0) {
        const cap = limit.current;
        setEvents(previous => [entry, ...previous].slice(0, cap));
      }
      if (payload && typeof payload === "object" && "source_id" in payload && typeof payload.source_id === "number") {
        const id = payload.source_id;
        if (message.type === "scan_progress") {
          const progress = payload as ScanProgressEvent;
          setActiveScans(previous => ({ ...previous, [id]: progress }));
        } else if (message.type === "scan_complete") {
          setActiveScans(previous => {
            const next = { ...previous };
            delete next[id];
            return next;
          });
        }
      }
      callback.current?.(entry);
    };
    for (const name of names) stream.addEventListener(name, receive);
    return () => {
      for (const name of names) stream.removeEventListener(name, receive);
      stream.close();
    };
  }, []);

  const clearEvents = useCallback(() => setEvents([]), []);
  return { status, events, activeScans, clearEvents };
}
