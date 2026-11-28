import { CopyButton } from "./CopyButton";
import { copyableText, renderCode, type CodeLang } from "@/lib/highlight";

export function CodeBlock({
  code,
  lang = "text",
  label,
  copyText,
  copy = true,
  className = "",
}: {
  code: string;
  lang?: CodeLang;
  label?: string;
  copyText?: string;
  copy?: boolean;
  className?: string;
}) {
  return (
    <figure
      className={`min-w-0 overflow-hidden rounded-md border border-line bg-ink ${className}`}
    >
      <figcaption className="flex items-center justify-between gap-3 border-b border-line bg-panel px-3 py-1.5">
        <span className="truncate font-mono text-[10.5px] uppercase tracking-[0.18em] text-ash">
          {label ?? lang}
        </span>
        {copy && <CopyButton text={copyText ?? copyableText(code, lang)} />}
      </figcaption>
      <pre className="overflow-x-auto px-4 py-3.5 font-mono text-[12.5px] leading-[1.7] text-bone">
        <code>{renderCode(code, lang)}</code>
      </pre>
    </figure>
  );
}
