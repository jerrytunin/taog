import Link from "next/link";
import { GitHubIcon, HornMark } from "./Brand";
import { REPO_URL, VERSION } from "@/lib/site";

const NAV = [
  { href: "/#architecture", label: "Architecture", code: "01", page: "home" },
  { href: "/#matrix", label: "Matrix", code: "02", page: "home" },
  { href: "/#mcp", label: "MCP", code: "03", page: "home" },
  { href: "/docs/", label: "Docs", code: "04", page: "docs" },
] as const;

type Page = "home" | "docs";

function NavItem({
  item,
  active,
  compact = false,
}: {
  item: (typeof NAV)[number];
  active: boolean;
  compact?: boolean;
}) {
  return (
    <Link
      href={item.href}
      aria-current={active ? "page" : undefined}
      className={`group flex items-center gap-2 whitespace-nowrap border-b-2 font-mono text-[11.5px] uppercase tracking-[0.14em] transition-colors ${
        compact ? "px-3 py-2.5" : "h-14 px-3.5"
      } ${
        active
          ? "border-signal text-bone"
          : "border-transparent text-ash hover:text-bone"
      }`}
    >
      <span className="text-[10px] text-signal/80">{item.code}</span>
      {item.label}
    </Link>
  );
}

export function SiteHeader({ page = "home" }: { page?: Page }) {
  return (
    <header className="sticky top-0 z-40 border-b border-line bg-ink/90 backdrop-blur-md">
      <div className="mx-auto flex h-14 max-w-7xl items-center justify-between gap-4 px-4 sm:px-6 lg:px-8">
        <Link href="/" aria-label="Taog home" className="group flex items-center gap-3">
          <HornMark size={28} />
          <span className="flex items-baseline gap-2.5">
            <span className="font-mono text-[15px] font-semibold uppercase tracking-[0.2em] text-bone transition-colors group-hover:text-signal">
              taog
            </span>
            <span className="hidden font-mono text-[10.5px] uppercase tracking-[0.2em] text-ash lg:inline">
              storage intelligence
            </span>
          </span>
        </Link>

        <nav aria-label="Primary" className="hidden md:flex">
          {NAV.map((item) => (
            <NavItem key={item.href} item={item} active={item.page === "docs" && page === "docs"} />
          ))}
        </nav>

        <div className="flex items-center gap-3">
          <span className="hidden font-mono text-[11px] tabular-nums text-ash xl:inline">
            v{VERSION}
          </span>
          <a
            href={REPO_URL}
            target="_blank"
            rel="noreferrer"
            className="inline-flex h-8 items-center gap-2 rounded border border-line bg-panel px-3 font-mono text-[11px] uppercase tracking-[0.14em] text-bone transition-colors hover:border-signal/60 hover:text-signal"
          >
            <GitHubIcon className="h-3.5 w-3.5" />
            <span>GitHub</span>
            <span aria-hidden="true" className="text-ash">
              ↗
            </span>
          </a>
        </div>
      </div>

      <nav aria-label="Primary, compact" className="border-t border-line md:hidden">
        <div className="mx-auto flex max-w-7xl overflow-x-auto px-1 sm:px-3">
          {NAV.map((item) => (
            <NavItem
              key={item.href}
              item={item}
              compact
              active={item.page === "docs" && page === "docs"}
            />
          ))}
        </div>
      </nav>
    </header>
  );
}
