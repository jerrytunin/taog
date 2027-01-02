"use client";

import { useState, type PointerEvent } from "react";
import { isFilmstripThumb, thumbUrl, type FileRecord } from "@/lib/api";

const FRAME_MARKS = ["10%", "35%", "65%", "85%"] as const;
type FrameIndex = 0 | 1 | 2 | 3;

export interface FilmstripThumbProps {
  file: Pick<FileRecord, "filename" | "ext" | "magic_mime" | "thumb_path">;
  variant: "compact" | "card" | "drawer";
}

function fallbackLabel(file: FilmstripThumbProps["file"]): string {
  const ext = (file.ext || "").replace(/^\./, "").slice(0, 5).toUpperCase();
  if (ext) return ext;
  const sub = file.magic_mime?.split("/")[1]?.slice(0, 5).toUpperCase();
  return sub || "FILE";
}

export function FilmstripThumb({ file, variant }: FilmstripThumbProps) {
  const src = thumbUrl(file.thumb_path);
  const filmstrip = isFilmstripThumb(file.thumb_path);
  const [brokenSrc, setBrokenSrc] = useState("");
  const [frame, setFrame] = useState<FrameIndex>(0);

  const label = fallbackLabel(file);
  const isAudio = file.magic_mime?.startsWith("audio/");

  function handlePointerMove(event: PointerEvent<HTMLDivElement>) {
    const rect = event.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    const ratio = Math.min(0.999, Math.max(0, (event.clientX - rect.left) / rect.width));
    const next = Math.floor(ratio * 4) as FrameIndex;
    setFrame((prev) => (prev === next ? prev : next));
  }

  if (!src || src === brokenSrc || isAudio) {
    if (variant === "compact") {
      return (
        <div
          aria-hidden="true"
          className="flex h-14 w-14 shrink-0 items-center justify-center rounded border border-[#242927] bg-[#0b0d0c] font-mono text-[10px] font-semibold tracking-wider text-[#8b948f]"
        >
          {label}
        </div>
      );
    }
    if (variant === "drawer") return null;
    return (
      <div className="grid aspect-video w-full place-items-center rounded border border-[#242927] bg-[#0b0d0c] text-center font-mono">
        <div>
          <strong className="text-sm text-[#f3f2ed]">{label}</strong>
          <div className="mt-0.5 text-[11px] text-[#8b948f]">{file.magic_mime || "Unknown MIME"}</div>
        </div>
      </div>
    );
  }

  if (!filmstrip) {
    if (variant === "compact") {
      return (
        // eslint-disable-next-line @next/next/no-img-element -- served by Go API.
        <img
          src={src}
          alt=""
          loading="lazy"
          onError={() => setBrokenSrc(src)}
          className="h-14 w-14 shrink-0 rounded border border-[#242927] bg-[#0b0d0c] object-cover"
        />
      );
    }
    return (
      <div className={`overflow-hidden rounded border border-[#242927] bg-[#0b0d0c] ${variant === "drawer" ? "p-2" : "aspect-video grid place-items-center"}`}>
        {/* eslint-disable-next-line @next/next/no-img-element -- served by Go API. */}
        <img
          src={src}
          alt={file.filename}
          onError={() => setBrokenSrc(src)}
          className={variant === "drawer" ? "mx-auto max-h-60 w-auto object-contain" : "h-full w-full object-contain"}
        />
      </div>
    );
  }

  const containerClass =
    variant === "compact"
      ? "relative flex h-14 w-14 shrink-0 items-center justify-start overflow-hidden rounded border border-[#242927] bg-[#0b0d0c]"
      : "relative flex aspect-video w-full items-center justify-start overflow-hidden rounded border border-[#242927] bg-[#0b0d0c]";

  const sprite = (
    <div
      className={containerClass}
      onPointerMove={handlePointerMove}
      onPointerLeave={variant === "drawer" ? undefined : () => setFrame(0)}
      title="Move pointer across thumbnail to scrub 4 video keyframes"
    >
      {/* eslint-disable-next-line @next/next/no-img-element -- 4-frame horizontal sprite served by Go API. */}
      <img
        src={src}
        alt={variant === "compact" ? "" : `${file.filename} keyframe ${frame + 1} of 4`}
        loading={variant === "compact" ? "lazy" : undefined}
        draggable={false}
        onError={() => setBrokenSrc(src)}
        className="h-auto shrink-0 max-w-none select-none"
        style={{ width: "400%", transform: `translateX(-${frame * 25}%)` }}
      />
      {variant !== "compact" && (
        <span className="pointer-events-none absolute right-1.5 top-1.5 rounded bg-[#0b0d0c]/85 px-1.5 py-0.5 font-mono text-[10px] text-[#06b6d4]">
          {frame + 1}/4 · {FRAME_MARKS[frame]}
        </span>
      )}
      <div className="pointer-events-none absolute inset-x-0 bottom-0 grid grid-cols-4 gap-px bg-[#0b0d0c]/60 p-px" aria-hidden="true">
        {FRAME_MARKS.map((mark, idx) => (
          <span
            key={mark}
            className={`h-1 transition-colors ${idx === frame ? "bg-[#f59e0b]" : "bg-[#8b948f]/40"}`}
          />
        ))}
      </div>
    </div>
  );

  if (variant !== "drawer") return sprite;

  return (
    <div className="space-y-2">
      {sprite}
      <div className="grid grid-cols-4 gap-1.5" role="group" aria-label="Video keyframes">
        {FRAME_MARKS.map((mark, idx) => {
          const fi = idx as FrameIndex;
          const active = frame === fi;
          return (
            <button
              key={mark}
              type="button"
              onClick={() => setFrame(fi)}
              onMouseEnter={() => setFrame(fi)}
              aria-pressed={active}
              className={`cursor-pointer overflow-hidden rounded border bg-[#0b0d0c] transition-colors ${active ? "border-[#f59e0b]" : "border-[#242927] hover:border-[#8b948f]"}`}
            >
              <div className="flex aspect-video w-full items-center justify-start overflow-hidden">
                {/* eslint-disable-next-line @next/next/no-img-element -- 4-frame sprite strip. */}
                <img
                  src={src}
                  alt=""
                  draggable={false}
                  className="h-auto shrink-0 max-w-none select-none"
                  style={{ width: "400%", transform: `translateX(-${fi * 25}%)` }}
                />
              </div>
              <div className={`py-0.5 text-center font-mono text-[10px] ${active ? "text-[#f59e0b]" : "text-[#8b948f]"}`}>
                {mark}
              </div>
            </button>
          );
        })}
      </div>
    </div>
  );
}
