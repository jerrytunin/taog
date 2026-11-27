export default function IntegrityPage() {
  const checks = [
    {
      title: "Bit-Rot Scrubber",
      badge: "0 OPEN",
      desc: "Flags silent checksum drift when file size and mtime remain unchanged but BLAKE3 diverges.",
    },
    {
      title: "1-Click Self-Healer",
      badge: "STANDBY",
      desc: "Restores corrupted blocks directly from any verified healthy duplicate copy on NAS or VMs.",
    },
    {
      title: "Magic-Byte Sniffer",
      badge: "512B MIME",
      desc: "Detects truncated media/archives and mismatched extensions with 1-click Fix Extension.",
    },
  ];

  return (
    <div className="space-y-6">
      <section className="border border-[#242927] bg-[#131615] rounded-md p-5">
        <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">
          Tab 05 // Bit-Rot & File Health
        </p>
        <h1 className="text-xl font-semibold tracking-tight mt-1">
          Bit-Rot Self-Healer, Broken Files & Bad Extension Fixer
        </h1>
        <p className="text-sm text-[#8b948f] mt-2">
          Continuously audits stored BLAKE3 digests and 512-byte magic headers via{" "}
          <span className="font-mono text-[#f3f2ed]">bitrot_events</span>.
        </p>
      </section>

      <section className="grid grid-cols-1 md:grid-cols-3 gap-3">
        {checks.map((c) => (
          <div
            key={c.title}
            className="border border-[#242927] bg-[#131615] rounded-md p-4 space-y-2"
          >
            <div className="flex items-center justify-between">
              <span className="text-sm font-semibold text-[#f3f2ed]">{c.title}</span>
              <span className="font-mono text-[10px] px-2 py-0.5 rounded border border-[#10b981]/40 bg-[#10b981]/10 text-[#10b981]">
                {c.badge}
              </span>
            </div>
            <p className="text-xs text-[#8b948f]">{c.desc}</p>
          </div>
        ))}
      </section>
    </div>
  );
}
