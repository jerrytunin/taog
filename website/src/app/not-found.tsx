import Link from "next/link";
import { SiteFooter } from "@/components/SiteFooter";
import { SiteHeader } from "@/components/SiteHeader";

export default function NotFound() {
  return (
    <>
      <SiteHeader />
      <main id="main" className="relative overflow-hidden border-b border-line">
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 bg-grid [mask-image:radial-gradient(ellipse_50%_70%_at_50%_0%,#000_15%,transparent_70%)]"
        />
        <div className="relative mx-auto max-w-3xl px-4 py-28 text-center sm:px-6 lg:py-36">
          <p className="font-mono text-[11px] uppercase tracking-[0.22em] text-fault">404 · ENOENT</p>
          <h1 className="mt-5 text-balance text-4xl font-semibold tracking-[-0.03em] text-bone sm:text-5xl">
            This path is not in the index.
          </h1>
          <p className="mx-auto mt-5 max-w-md text-pretty leading-relaxed text-ash">
            No file, no hardlink, no verified duplicate. Try the landing page or the self-hosting
            docs instead.
          </p>
          <div className="mt-9 flex flex-wrap justify-center gap-3">
            <Link
              href="/"
              className="inline-flex h-11 items-center rounded bg-signal px-5 font-mono text-[12px] font-semibold uppercase tracking-[0.14em] text-ink transition-colors hover:bg-bone"
            >
              Home
            </Link>
            <Link
              href="/docs/"
              className="inline-flex h-11 items-center rounded border border-line bg-panel px-5 font-mono text-[12px] uppercase tracking-[0.14em] text-bone transition-colors hover:border-signal/60 hover:text-signal"
            >
              Docs
            </Link>
          </div>
        </div>
      </main>
      <SiteFooter />
    </>
  );
}
