import type { ReactNode } from "react";

export type CodeLang = "bash" | "json" | "yaml" | "nginx" | "js" | "text";

const JSON_TOKEN =
  /("(?:[^"\\]|\\.)*")(\s*:)?|(-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b)|\b(true|false|null)\b/g;

function highlightJsonLine(line: string): ReactNode[] {
  const out: ReactNode[] = [];
  let last = 0;
  let k = 0;
  for (const m of line.matchAll(JSON_TOKEN)) {
    const start = m.index ?? 0;
    if (start > last) out.push(line.slice(last, start));
    if (m[1] !== undefined) {
      if (m[2] !== undefined) {
        out.push(
          <span key={k++} className="text-ash">
            {m[1]}
          </span>,
          m[2],
        );
      } else {
        out.push(
          <span key={k++} className="text-bone">
            {m[1]}
          </span>,
        );
      }
    } else {
      out.push(
        <span key={k++} className="text-signal">
          {m[0]}
        </span>,
      );
    }
    last = start + m[0].length;
  }
  if (last < line.length) out.push(line.slice(last));
  return out;
}

function commentMarker(lang: CodeLang): string | null {
  if (lang === "bash" || lang === "yaml" || lang === "nginx") return "#";
  if (lang === "js") return "//";
  return null;
}

/** Strips "$ " shell prompts so copied commands paste cleanly. */
export function copyableText(code: string, lang: CodeLang): string {
  const trimmed = code.replace(/\n$/, "");
  if (lang !== "bash") return trimmed;
  return trimmed
    .split("\n")
    .filter((l) => !l.trimStart().startsWith("#"))
    .map((l) => l.replace(/^\$ /, ""))
    .join("\n");
}

/** Minimal, dependency-free line renderer: dims comments, marks prompts, tints JSON. */
export function renderCode(code: string, lang: CodeLang): ReactNode {
  const marker = commentMarker(lang);
  const lines = code.replace(/\n$/, "").split("\n");
  return lines.map((line, i) => {
    const trimmed = line.trimStart();
    if (marker && trimmed.startsWith(marker)) {
      return (
        <span key={i} className="block text-ash">
          {line}
        </span>
      );
    }
    if (lang === "bash" && line.startsWith("$ ")) {
      return (
        <span key={i} className="block">
          <span className="select-none text-signal">$ </span>
          {line.slice(2)}
        </span>
      );
    }
    if (lang === "json") {
      return (
        <span key={i} className="block">
          {line ? highlightJsonLine(line) : " "}
        </span>
      );
    }
    return (
      <span key={i} className="block">
        {line || " "}
      </span>
    );
  });
}
