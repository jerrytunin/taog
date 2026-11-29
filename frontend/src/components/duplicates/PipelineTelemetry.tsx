import { formatBytes, type ExactReport } from "@/lib/api";

export function PipelineTelemetry({ report }: { report: ExactReport }) {
  const stages = [
    { code: "Stage 1", label: "Size-group candidates", value: report.stage1_candidates, bar: "bg-[#8b948f]" },
    { code: "Stage 2", label: "4 KB edge hashed", value: report.stage2_hashed, bar: "bg-[#06b6d4]" },
    { code: "Stage 3", label: "Full BLAKE3 hashed", value: report.stage3_hashed, bar: "bg-[#f59e0b]" },
    { code: "Reused", label: "Hardlink digests reused", value: report.stage3_hardlink_reused, bar: "bg-[#10b981]" },
  ];
  const max = Math.max(1, ...stages.map((stage) => stage.value));

  return (
    <section className="space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5" aria-labelledby="pipeline-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">Last Scan Telemetry</p>
          <h2 id="pipeline-heading" className="text-base font-semibold">3-Stage BLAKE3 Pipeline Funnel</h2>
        </div>
        <div className="flex flex-wrap gap-4 font-mono text-xs">
          <span>
            <span className="text-[#8b948f]">Groups </span>
            <span className="text-[#f3f2ed]">{report.groups.length.toLocaleString()}</span>
          </span>
          <span>
            <span className="text-[#8b948f]">Hardlink-only </span>
            <span className="text-[#10b981]">{report.hardlink_only_groups.toLocaleString()}</span>
          </span>
          <span>
            <span className="text-[#8b948f]">Wasted </span>
            <span className="text-[#ef4444]">{formatBytes(report.total_wasted_bytes)}</span>
          </span>
        </div>
      </div>
      <ol className="space-y-2">
        {stages.map((stage) => (
          <li key={stage.code} className="grid grid-cols-[5rem_1fr_5rem] items-center gap-3 font-mono text-xs sm:grid-cols-[5rem_12rem_1fr_5rem]">
            <span className="uppercase tracking-wider text-[#f59e0b]">{stage.code}</span>
            <span className="hidden text-[#8b948f] sm:block">{stage.label}</span>
            <div className="h-3 overflow-hidden rounded bg-[#0b0d0c]" role="img" aria-label={`${stage.label}: ${stage.value}`}>
              <div className={`h-full ${stage.bar}`} style={{ width: `${(stage.value / max) * 100}%` }} />
            </div>
            <span className="text-right tabular-nums text-[#f3f2ed]">{stage.value.toLocaleString()}</span>
          </li>
        ))}
      </ol>
    </section>
  );
}
