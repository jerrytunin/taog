export default function DuplicatesPage() {
  const stages = [
    { stage: "Stage 1", title: "Byte Size Grouping", detail: "Zero disk reads for unique sizes; filters ~95%+ of files instantly." },
    { stage: "Stage 2", title: "4 KB Edge BLAKE3", detail: "Reads first 2 KB + last 2 KB only for identical-size candidates." },
    { stage: "Stage 3", title: "Full Streaming BLAKE3", detail: "Cryptographic 256-bit verification + (device_id, inode) hardlink check." },
  ];

  return (
    <div className="space-y-6">
      <section className="border border-[#242927] bg-[#131615] rounded-md p-5">
        <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">
          Tab 03 // Exact & Merkle Deduplication
        </p>
        <h1 className="text-xl font-semibold tracking-tight mt-1">
          Exact BLAKE3 Duplicates, Whole-Folder Clones & Hardlink Inspector
        </h1>
        <p className="text-sm text-[#8b948f] mt-2">
          Distinguishes true wasted space from same-inode hardlinks (reporting{" "}
          <span className="font-mono text-[#10b981]">0 B Wasted</span>) and rolls up identical directory trees via{" "}
          <span className="font-mono text-[#f3f2ed]">dir_merkle</span>.
        </p>
      </section>

      <section className="grid grid-cols-1 md:grid-cols-3 gap-3">
        {stages.map((s) => (
          <div
            key={s.stage}
            className="border border-[#242927] bg-[#131615] rounded-md p-4 space-y-1.5"
          >
            <div className="font-mono text-[11px] uppercase tracking-wider text-[#f59e0b]">
              {s.stage}
            </div>
            <div className="text-sm font-semibold text-[#f3f2ed]">{s.title}</div>
            <p className="text-xs text-[#8b948f]">{s.detail}</p>
          </div>
        ))}
      </section>

      <section className="border border-dashed border-[#242927] bg-[#131615]/50 rounded-md p-8 text-center space-y-2">
        <p className="font-mono text-xs uppercase tracking-widest text-[#8b948f]">
          No Exact Duplicate Groups Indexed Yet (Task T4)
        </p>
        <p className="text-sm text-[#8b948f] max-w-xl mx-auto">
          Safe remediation modes (Quarantine, Hardlink, Symlink, Delete) respect all configured Protected Paths before altering any file.
        </p>
      </section>
    </div>
  );
}
