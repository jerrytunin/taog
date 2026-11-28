import Link from "next/link";
import { HornMark } from "./Brand";
import { ISSUES_URL, LICENSE_URL, REPO_URL, VERSION } from "@/lib/site";

type FooterLink = { href: string; label: string; external?: boolean };

const COLUMNS: { title: string; links: FooterLink[] }[] = [
  {
    title: "Platform",
    links: [
      { href: "/#architecture", label: "Architecture" },
      { href: "/#matrix", label: "Consolidation matrix" },
      { href: "/#mcp", label: "MCP integration" },
    ],
  },
  {
    title: "Self-host",
    links: [
      { href: "/docs/#quickstart", label: "Quickstart" },
      { href: "/docs/#environment", label: "Environment" },
      { href: "/docs/#rest", label: "API reference" },
      { href: "/docs/#safety", label: "Safety model" },
    ],
  },
  {
    title: "Source",
    links: [
      { href: REPO_URL, label: "GitHub", external: true },
      { href: ISSUES_URL, label: "Issues", external: true },
      { href: LICENSE_URL, label: "MIT License", external: true },
    ],
  },
];

export function SiteFooter() {
  return (
    <footer className="border-t border-line bg-panel/40">
      <div className="mx-auto grid max-w-7xl grid-cols-1 gap-10 px-4 py-14 sm:px-6 lg:grid-cols-12 lg:px-8">
        <div className="lg:col-span-6">
          <Link href="/" className="inline-flex items-center gap-3" aria-label="Taog home">
            <HornMark size={32} />
            <span className="font-mono text-base font-semibold uppercase tracking-[0.2em] text-bone">
              taog
            </span>
          </Link>
          <p className="mt-5 max-w-sm text-sm leading-relaxed text-ash">
            GOAT spelled backwards. Open-source storage intelligence for people who keep
            everything — and want to know it is all still intact.
          </p>
          <p className="mt-6 font-mono text-[11px] uppercase tracking-[0.18em] text-ash">
            MIT licensed · v{VERSION}
          </p>
        </div>

        {COLUMNS.map((col) => (
          <div key={col.title} className="lg:col-span-2">
            <h2 className="font-mono text-[11px] uppercase tracking-[0.2em] text-signal">
              {col.title}
            </h2>
            <ul className="mt-4 space-y-2.5">
              {col.links.map((link) => (
                <li key={link.href}>
                  {link.external ? (
                    <a
                      href={link.href}
                      target="_blank"
                      rel="noreferrer"
                      className="text-sm text-ash transition-colors hover:text-bone"
                    >
                      {link.label} <span aria-hidden="true">↗</span>
                    </a>
                  ) : (
                    <Link href={link.href} className="text-sm text-ash transition-colors hover:text-bone">
                      {link.label}
                    </Link>
                  )}
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>

      <div className="border-t border-line">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center justify-between gap-2 px-4 py-3 font-mono text-[11px] text-ash sm:px-6 lg:px-8">
          <span>TAOG // GO + SQLITE WAL/FTS5 + BLAKE3</span>
          <span>MCP POST /mcp · SSE /api/v1/events</span>
        </div>
      </div>
    </footer>
  );
}
