export default function TreemapPage() {
  const tiers = [
    { name: "Hot", window: "< 30 days", hint: "Active downloads, configs, recent media" },
    { name: "Warm", window: "1 – 6 months", hint: "Recent project builds & working assets" },
    { name: "Cold", window: "6 months – 2 years", hint: "Candidates for archive compression" },
    { name: "Frozen", window: "> 2 years", hint: "Long-term archival storage / backups" },
  ];

  return (
    <div className="space-y-6">
      <section className="border border-[#242927] bg-[#131615] rounded-md p-5">
        <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">
          Tab 02 // Storage Analytics
        </p>
        <h1 className="text-xl font-semibold tracking-tight mt-1">
          Interactive Treemap, 24h/7d/30d Growth Diff & Cold Data Tiering
        </h1>
        <p className="text-sm text-[#8b948f] mt-2">
          Powered by historical directory snapshots (`snapshots` table) to pinpoint exact byte deltas across Unraid shares and mounted Linux/Windows VMs.
        </p>
      </section>

      <section className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
        {tiers.map((tier) => (
          <div
            key={tier.name}
            className="border border-[#242927] bg-[#131615] rounded-md p-4 space-y-2"
          >
            <div className="flex items-center justify-between font-mono text-xs">
              <span className="uppercase tracking-wider text-[#f59e0b]">
                {tier.name} Tier
              </span>
              <span className="text-[#8b948f]">{tier.window}</span>
            </div>
            <div className="font-mono text-xl font-semibold tabular-nums text-[#f3f2ed]">
              0 B
            </div>
            <p className="text-xs text-[#8b948f]">{tier.hint}</p>
          </div>
        ))}
      </section>

      <section className="border border-dashed border-[#242927] bg-[#131615]/50 rounded-md p-8 text-center space-y-2">
        <p className="font-mono text-xs uppercase tracking-widest text-[#8b948f]">
          Awaiting Initial Snapshot (Task T7)
        </p>
        <p className="text-sm text-[#8b948f] max-w-xl mx-auto">
          Once a scan source completes at least two passes, interactive treemap drill-downs and 24h / 7d / 30d growth deltas render here.
        </p>
      </section>
    </div>
  );
}
