/** The Taog horn mark — identical geometry to frontend/public/taog.svg. */
export function HornMark({
  size = 28,
  className = "",
}: {
  size?: number;
  className?: string;
}) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 32 32"
      fill="none"
      aria-hidden="true"
      className={`shrink-0 ${className}`}
    >
      <rect x="1" y="1" width="30" height="30" rx="5" fill="#131615" stroke="#242927" />
      <path
        d="M8 10L11 6L16 12L21 6L24 10L20 18L16 25L12 18L8 10Z"
        stroke="#f59e0b"
        strokeWidth="2"
        strokeLinejoin="round"
      />
      <circle cx="16" cy="16" r="2" fill="#10b981" />
    </svg>
  );
}

export function GitHubIcon({ className = "h-4 w-4" }: { className?: string }) {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" className={className} fill="currentColor">
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
    </svg>
  );
}

export type Status = "live" | "t8";

export function StatusPill({
  status,
  children,
  className = "",
}: {
  status: Status;
  children?: React.ReactNode;
  className?: string;
}) {
  const live = status === "live";
  return (
    <span
      className={`inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-sm border px-1.5 py-0.5 font-mono text-[10px] uppercase leading-none tracking-[0.14em] ${
        live
          ? "border-verified/35 bg-verified/10 text-verified"
          : "border-signal/35 bg-signal/10 text-signal"
      } ${className}`}
    >
      <span className={`h-1 w-1 rounded-full ${live ? "bg-verified" : "bg-signal"}`} />
      {children ?? (live ? "Live" : "T8")}
    </span>
  );
}

export function SectionHeader({
  index,
  kicker,
  title,
  children,
}: {
  index: string;
  kicker: string;
  title: React.ReactNode;
  children?: React.ReactNode;
}) {
  return (
    <div className="grid grid-cols-1 gap-5 lg:grid-cols-12 lg:gap-8">
      <p className="flex items-center gap-3 self-start pt-2 font-mono text-[11px] uppercase tracking-[0.22em] text-ash lg:col-span-3">
        <span className="text-signal">§{index}</span>
        <span aria-hidden="true" className="h-px w-8 bg-line" />
        {kicker}
      </p>
      <div className="lg:col-span-9">
        <h2 className="max-w-3xl text-balance text-3xl font-semibold leading-[1.08] tracking-[-0.028em] text-bone sm:text-4xl lg:text-[2.75rem]">
          {title}
        </h2>
        {children && (
          <div className="mt-5 max-w-2xl text-pretty text-base leading-relaxed text-ash sm:text-[17px]">
            {children}
          </div>
        )}
      </div>
    </div>
  );
}
