"use client";

import { useEffect, useRef, useState } from "react";

type CopyState = "idle" | "copied" | "failed";

export function CopyButton({
  text,
  label = "Copy",
  className = "",
}: {
  text: string;
  label?: string;
  className?: string;
}) {
  const [state, setState] = useState<CopyState>("idle");
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  useEffect(() => () => clearTimeout(timer.current), []);

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setState("copied");
    } catch {
      setState("failed");
    }
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setState("idle"), 1800);
  }

  return (
    <button
      type="button"
      onClick={copy}
      className={`inline-flex h-6 shrink-0 items-center gap-1.5 rounded border px-2 font-mono text-[10.5px] uppercase tracking-[0.14em] transition-colors ${
        state === "copied"
          ? "border-verified/40 bg-verified/10 text-verified"
          : state === "failed"
            ? "border-fault/40 bg-fault/10 text-fault"
            : "border-line bg-ink text-ash hover:border-signal/50 hover:text-bone"
      } ${className}`}
    >
      <svg viewBox="0 0 16 16" aria-hidden="true" className="h-3 w-3" fill="none">
        {state === "copied" ? (
          <path d="M3 8.5l3 3 7-7" stroke="currentColor" strokeWidth="1.6" />
        ) : (
          <>
            <rect x="5.5" y="5.5" width="8" height="8" rx="1.2" stroke="currentColor" strokeWidth="1.3" />
            <path d="M10.5 3.5v-.3c0-.66-.54-1.2-1.2-1.2H3.7c-.66 0-1.2.54-1.2 1.2v5.6c0 .66.54 1.2 1.2 1.2h.3" stroke="currentColor" strokeWidth="1.3" />
          </>
        )}
      </svg>
      <span aria-live="polite">
        {state === "copied" ? "Copied" : state === "failed" ? "Select & copy" : label}
      </span>
    </button>
  );
}
