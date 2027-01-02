"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { API_BASE, fetchJobs, type JobRecord, type ScanProgressEvent } from "./api";

export type SSEConnectionState = "connecting" | "connected" | "disconnected";
export interface TaogEventEntry {
  id: string;
  event: string;
  timestamp: string;
  payload: unknown;
}

const MAX_STORED_EVENTS = 200;
const EVENT_NAMES = [
  "ready",
  "scan_progress",
  "scan_complete",
  "job_started",
  "job_complete",
  "bitrot_detected",
  "scrub_complete",
  "bitrot_healed",
  "remediation_dry_run",
  "remediation_complete",
];

type EventListener = (entry: TaogEventEntry) => void;

interface TaogEventsContextValue {
  status: SSEConnectionState;
  events: TaogEventEntry[];
  activeScans: Record<number, ScanProgressEvent>;
  activeJobs: Record<string, JobRecord>;
  refreshJobs: () => Promise<void>;
  clearEvents: () => void;
  subscribe: (listener: EventListener) => () => void;
}

const TaogEventsContext = createContext<TaogEventsContextValue | null>(null);

export function TaogEventsProvider({ children }: { children: React.ReactNode }) {
  const [status, setStatus] = useState<SSEConnectionState>("connecting");
  const [events, setEvents] = useState<TaogEventEntry[]>([]);
  const [activeScans, setActiveScans] = useState<Record<number, ScanProgressEvent>>({});
  const [activeJobs, setActiveJobs] = useState<Record<string, JobRecord>>({});
  const listenersRef = useRef<Set<EventListener>>(new Set());

  const refreshJobs = useCallback(async () => {
    try {
      const jobs = await fetchJobs();
      const next: Record<string, JobRecord> = {};
      for (const job of jobs) {
        if (job.status === "running") next[job.id] = job;
      }
      setActiveJobs(next);
    } catch {
      // Keep last known job map during transient disconnects.
    }
  }, []);

  const subscribe = useCallback((listener: EventListener) => {
    listenersRef.current.add(listener);
    return () => {
      listenersRef.current.delete(listener);
    };
  }, []);

  const clearEvents = useCallback(() => setEvents([]), []);

  useEffect(() => {
    void refreshJobs();
    const stream = new EventSource(`${API_BASE}/api/v1/events`);
    let sequence = 0;

    stream.onopen = () => {
      setStatus("connected");
      void refreshJobs();
    };
    stream.onerror = () => {
      setStatus(stream.readyState === EventSource.CONNECTING ? "connecting" : "disconnected");
    };

    const receive = (message: MessageEvent<string>) => {
      let payload: unknown;
      try {
        payload = JSON.parse(message.data);
      } catch {
        payload = message.data;
      }
      const timestamp = new Date().toISOString();
      const entry: TaogEventEntry = {
        id: `${timestamp}-${++sequence}`,
        event: message.type,
        timestamp,
        payload,
      };
      setEvents((previous) => [entry, ...previous].slice(0, MAX_STORED_EVENTS));

      if (message.type === "scan_progress" && payload && typeof payload === "object" && "source_id" in payload && typeof payload.source_id === "number") {
        const progress = payload as ScanProgressEvent;
        setActiveScans((previous) => ({ ...previous, [progress.source_id]: progress }));
      } else if (message.type === "scan_complete" && payload && typeof payload === "object" && "source_id" in payload && typeof payload.source_id === "number") {
        const id = payload.source_id;
        setActiveScans((previous) => {
          if (!(id in previous)) return previous;
          const next = { ...previous };
          delete next[id];
          return next;
        });
      } else if (message.type === "job_started" && payload && typeof payload === "object" && "id" in payload) {
        const job = payload as JobRecord;
        setActiveJobs((previous) => ({ ...previous, [job.id]: job }));
      } else if (message.type === "job_complete" && payload && typeof payload === "object" && "id" in payload) {
        const job = payload as JobRecord;
        setActiveJobs((previous) => {
          if (!(job.id in previous)) return previous;
          const next = { ...previous };
          delete next[job.id];
          return next;
        });
        if (job.kind === "scan") {
          setActiveScans((previous) => {
            if (!(job.source_id in previous)) return previous;
            const next = { ...previous };
            delete next[job.source_id];
            return next;
          });
        }
      }

      for (const listener of listenersRef.current) {
        listener(entry);
      }
    };

    for (const name of EVENT_NAMES) stream.addEventListener(name, receive);
    return () => {
      for (const name of EVENT_NAMES) stream.removeEventListener(name, receive);
      stream.close();
    };
  }, [refreshJobs]);

  const value = useMemo<TaogEventsContextValue>(() => ({
    status,
    events,
    activeScans,
    activeJobs,
    refreshJobs,
    clearEvents,
    subscribe,
  }), [status, events, activeScans, activeJobs, refreshJobs, clearEvents, subscribe]);

  return <TaogEventsContext.Provider value={value}>{children}</TaogEventsContext.Provider>;
}

export function useTaogEvents({
  onEvent,
  maxEntries = 40,
}: { onEvent?: (entry: TaogEventEntry) => void; maxEntries?: number } = {}) {
  const ctx = useContext(TaogEventsContext);
  if (!ctx) {
    throw new Error("useTaogEvents must be used within TaogEventsProvider");
  }
  const callbackRef = useRef(onEvent);
  useEffect(() => {
    callbackRef.current = onEvent;
  }, [onEvent]);

  useEffect(() => {
    if (!onEvent) return;
    return ctx.subscribe((entry) => callbackRef.current?.(entry));
  }, [ctx, Boolean(onEvent)]); // eslint-disable-line react-hooks/exhaustive-deps

  const cap = Math.max(0, Math.floor(maxEntries));
  const events = useMemo(() => (cap > 0 ? ctx.events.slice(0, cap) : []), [ctx.events, cap]);

  return {
    status: ctx.status,
    events,
    activeScans: ctx.activeScans,
    activeJobs: ctx.activeJobs,
    refreshJobs: ctx.refreshJobs,
    clearEvents: ctx.clearEvents,
  };
}
