"use client";

import { useEffect, useState } from "react";

type Level = "info" | "ok" | "warn" | "fault";
type StreamEvent = { kind: string; detail: string; meta?: string; level: Level };
type LogLine = { id: number; at: string; ev: StreamEvent };

/* Sample event vocabulary, modeled on Taog's scanner, dedup, and integrity engines. */
const EVENTS: StreamEvent[] = [
  { kind: "scan.progress", detail: "/mnt/user/media · 1,284 files/s", level: "info" },
  { kind: "dedup.group", detail: "3× DSC_0412.ARW", meta: "−48.2 MB", level: "warn" },
  { kind: "hardlink.skip", detail: "dev 64769 · ino 118204 already linked", meta: "0 B", level: "ok" },
  { kind: "merkle.clone", detail: "photos/2019 ≡ backup/photos-2019", meta: "−212 GB", level: "warn" },
  { kind: "ocr.indexed", detail: "scans/lease-2023-signed.pdf · 14 pp", level: "info" },
  { kind: "bitrot.detected", detail: "raw/IMG_7781.CR3 · digest drift", meta: "size= mtime=", level: "fault" },
  { kind: "heal.verified", detail: "IMG_7781.CR3 ← nas-02 donor", meta: "BLAKE3 ok", level: "ok" },
  { kind: "phash.match", detail: "IMG_2231.jpg ~ IMG_2231-edit.jpg", meta: "d=4", level: "info" },
  { kind: "magic.mismatch", detail: "clip_0093.mp4 → video/quicktime", level: "warn" },
  { kind: "snapshot.delta", detail: "/mnt/user/media/tv · 24h", meta: "+41.6 GB", level: "info" },
];

const LEVEL_TEXT: Record<Level, string> = {
  info: "text-bone",
  ok: "text-verified",
  warn: "text-signal",
  fault: "text-fault",
};

const VISIBLE = 6;
const BASE_SECONDS = 14 * 3600 + 2 * 60 + 11; // 14:02:11 — fixed so SSR and hydration agree

function clock(n: number): string {
  const ms = BASE_SECONDS * 1000 + n * 1370;
  const pad = (v: number, w = 2) => String(v).padStart(w, "0");
  const h = Math.floor(ms / 3_600_000) % 24;
  const m = Math.floor(ms / 60_000) % 60;
  const s = Math.floor(ms / 1000) % 60;
  return `${pad(h)}:${pad(m)}:${pad(s)}.${pad(ms % 1000, 3)}`;
}

function line(n: number): LogLine {
  return { id: n, at: clock(n), ev: EVENTS[n % EVENTS.length] };
}

type Telemetry = { tick: number; files: number; rate: number; log: LogLine[] };

const INITIAL: Telemetry = {
  tick: 0,
  files: 4_812_337,
  rate: 1284,
  log: Array.from({ length: VISIBLE }, (_, i) => line(i)),
};

function advance(prev: Telemetry): Telemetry {
  const tick = prev.tick + 1;
  // Deterministic pseudo-jitter keeps the motion organic without Math.random().
  const rate = 1100 + ((tick * 7919) % 420);
  return {
    tick,
    files: prev.files + Math.round(rate * 1.6),
    rate,
    log: [...prev.log.slice(1), line(VISIBLE - 1 + tick)],
  };
}

const SEGMENTS = 24;

function SegmentBar({ pct, tone }: { pct: number; tone: "signal" | "verified" | "idle" }) {
  const lit = Math.round((pct / 100) * SEGMENTS);
  const on = tone === "signal" ? "bg-signal" : tone === "verified" ? "bg-verified" : "bg-ash";
  return (
    <span className="flex h-2.5 items-stretch gap-[2px]" aria-hidden="true">
      {Array.from({ length: SEGMENTS }, (_, i) => (
        <span key={i} className={`w-full rounded-[1px] ${i < lit ? on : "bg-line"}`} />
      ))}
    </span>
  );
}

const TIERS = [
  { name: "Hot", age: "<30d", tb: 3.48, cls: "bg-signal" },
  { name: "Warm", age: "<6mo", tb: 6.95, cls: "bg-signal/45" },
  { name: "Cold", age: "<2y", tb: 11.97, cls: "bg-ash/55" },
  { name: "Frozen", age: "2y+", tb: 16.22, cls: "bg-ash/20" },
];
const TOTAL_TB = TIERS.reduce((sum, t) => sum + t.tb, 0);

function Readout({
  label,
  value,
  unit,
  note,
  tone = "text-bone",
}: {
  label: string;
  value: string;
  unit?: string;
  note: string;
  tone?: string;
}) {
  return (
    <div className="bg-panel px-4 py-3.5">
      <p className="font-mono text-[10px] uppercase tracking-[0.18em] text-ash">{label}</p>
      <p className={`mt-1.5 font-mono text-[22px] leading-none tabular-nums tracking-tight ${tone}`}>
        {value}
        {unit && <span className="ml-1 text-xs text-ash">{unit}</span>}
      </p>
      <p className="mt-1.5 truncate font-mono text-[10.5px] text-ash">{note}</p>
    </div>
  );
}

export function TelemetryPanel() {
  const [t, setT] = useState<Telemetry>(INITIAL);

  useEffect(() => {
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const id = window.setInterval(() => setT(advance), 1600);
    return () => window.clearInterval(id);
  }, []);

  const mediaPct = Math.min(100, 71 + (t.tick % 34));
  const mounts = [
    {
      path: "/mnt/user/media",
      pct: mediaPct,
      state: mediaPct >= 100 ? "verify" : `${t.rate.toLocaleString("en-US")}/s`,
      tone: "signal" as const,
    },
    { path: "/mnt/user/photos", pct: 100, state: "indexed", tone: "verified" as const },
    { path: "/mnt/vm/backups", pct: 0, state: "queued", tone: "idle" as const },
  ];

  return (
    <figure
      aria-label="Illustrative Taog telemetry, rendered from sample data"
      className="relative overflow-hidden rounded-lg border border-line bg-ink shadow-[0_0_0_1px_rgba(11,13,12,0.6),0_40px_80px_-40px_rgba(0,0,0,0.9)]"
    >
      <div aria-hidden="true" className="pointer-events-none absolute inset-0 bg-scanlines" />

      {/* Title bar */}
      <div className="relative flex items-center justify-between gap-3 border-b border-line bg-panel px-4 py-2.5">
        <div className="flex min-w-0 items-center gap-2.5">
          <span className="relative flex h-2 w-2">
            <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-verified/60" />
            <span className="relative inline-flex h-2 w-2 rounded-full bg-verified" />
          </span>
          <span className="font-mono text-[11px] uppercase tracking-[0.18em] text-bone">Telemetry</span>
          <span className="hidden truncate font-mono text-[11px] text-ash sm:inline">taog@docker-vm</span>
        </div>
        <div className="flex items-center gap-2">
          <span className="rounded-sm border border-line px-1.5 py-0.5 font-mono text-[9.5px] uppercase tracking-[0.16em] text-ash">
            Sample
          </span>
          <span className="font-mono text-[10.5px] uppercase tracking-[0.14em] text-verified">
            WAL · OK
          </span>
        </div>
      </div>

      {/* Readouts */}
      <div className="relative grid grid-cols-2 gap-px bg-line">
        <Readout
          label="Indexed files"
          value={t.files.toLocaleString("en-US")}
          note="3 sources · 2 hosts"
        />
        <Readout label="Capacity" value={TOTAL_TB.toFixed(2)} unit="TB" note="FTS5 · OCR · subtitles · archives" />
        <Readout
          label="Reclaimable"
          value="2.14"
          unit="TB"
          tone="text-signal"
          note="exact 1.31 · tree 0.61 · perceptual 0.22"
        />
        <Readout label="Bit-rot" value="1" unit="open" tone="text-fault" note="41 healed from verified donors · 30d" />
      </div>

      {/* Mounts */}
      <div className="relative border-t border-line px-4 py-3.5">
        <p className="mb-2.5 flex justify-between font-mono text-[10px] uppercase tracking-[0.18em] text-ash">
          <span>Mounts · ro,rslave</span>
          <span>io 4</span>
        </p>
        <ul className="space-y-2">
          {mounts.map((m) => (
            <li
              key={m.path}
              className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 sm:grid-cols-[9.5rem_minmax(0,1fr)_2.75rem_4.75rem]"
            >
              <span className="truncate font-mono text-[11.5px] text-bone">{m.path}</span>
              <span className="order-3 col-span-2 sm:order-none sm:col-span-1">
                <SegmentBar pct={m.pct} tone={m.tone} />
              </span>
              <span className="text-right font-mono text-[11px] tabular-nums text-bone sm:text-right">
                {m.pct}%
              </span>
              <span
                className={`hidden text-right font-mono text-[10.5px] uppercase tracking-wider sm:block ${
                  m.tone === "signal" ? "text-signal" : m.tone === "verified" ? "text-verified" : "text-ash"
                }`}
              >
                {m.state}
              </span>
            </li>
          ))}
        </ul>
      </div>

      {/* Tiers */}
      <div className="relative border-t border-line px-4 py-3.5">
        <p className="mb-2.5 font-mono text-[10px] uppercase tracking-[0.18em] text-ash">Age tiers · mtime</p>
        <div className="flex h-3 gap-[2px] overflow-hidden rounded-[2px]" aria-hidden="true">
          {TIERS.map((tier) => (
            <span key={tier.name} className={tier.cls} style={{ width: `${(tier.tb / TOTAL_TB) * 100}%` }} />
          ))}
        </div>
        <dl className="mt-2.5 grid grid-cols-4 gap-2">
          {TIERS.map((tier) => (
            <div key={tier.name} className="min-w-0">
              <dt className="flex items-center gap-1.5 font-mono text-[10px] uppercase tracking-wider text-ash">
                <span className={`h-1.5 w-1.5 rounded-[1px] ${tier.cls}`} />
                {tier.name}
              </dt>
              <dd className="mt-0.5 font-mono text-[11.5px] tabular-nums text-bone">
                {tier.tb.toFixed(2)}
                <span className="ml-1 text-[10px] text-ash">{tier.age}</span>
              </dd>
            </div>
          ))}
        </dl>
      </div>

      {/* Event stream */}
      <div className="relative border-t border-line bg-panel/60 px-4 py-3.5">
        <p className="mb-2 flex items-center justify-between font-mono text-[10px] uppercase tracking-[0.18em] text-ash">
          <span>Event stream</span>
          <span className="normal-case tracking-normal">
            GET /api/v1/events<span className="ml-0.5 inline-block animate-blink text-signal">▍</span>
          </span>
        </p>
        <ol className="h-[132px] overflow-hidden font-mono text-[11px] leading-[22px]" aria-hidden="true">
          {t.log.map((l, i) => (
            <li
              key={l.id}
              className={`grid grid-cols-[7rem_minmax(0,1fr)] gap-x-2.5 sm:grid-cols-[5.6rem_7.4rem_minmax(0,1fr)_auto] ${
                i === t.log.length - 1 && t.tick > 0 ? "animate-rise" : ""
              }`}
            >
              <span className="hidden tabular-nums text-ash sm:inline">{l.at}</span>
              <span className={`truncate ${LEVEL_TEXT[l.ev.level]}`}>{l.ev.kind}</span>
              <span className="truncate text-bone/80">{l.ev.detail}</span>
              <span className="hidden text-right tabular-nums text-ash sm:inline">{l.ev.meta}</span>
            </li>
          ))}
        </ol>
      </div>
    </figure>
  );
}
