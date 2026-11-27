"use client";

import { useEffect, useState } from "react";
import {
  createSource,
  fetchSources,
  type SourceItem,
} from "@/lib/api";

export default function SourcesPage() {
  const [sources, setSources] = useState<SourceItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const [name, setName] = useState("");
  const [host, setHost] = useState("");
  const [rootPath, setRootPath] = useState("");
  const [ioConcurrency, setIoConcurrency] = useState("2");
  const [cronSchedule, setCronSchedule] = useState("0 2 * * *");
  const [feedback, setFeedback] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  async function loadSources() {
    setLoading(true);
    try {
      const res = await fetchSources();
      setSources(res.sources);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load sources");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void loadSources();
  }, []);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setSubmitting(true);
    setFeedback(null);
    try {
      const created = await createSource({
        name: name.trim(),
        host: host.trim(),
        root_path: rootPath.trim(),
        io_concurrency: Number(ioConcurrency) || 2,
        cron_schedule: cronSchedule.trim(),
      });
      setSources((prev) =>
        [...prev, created].sort((a, b) => a.name.localeCompare(b.name)),
      );
      setName("");
      setHost("");
      setRootPath("");
      setFeedback({ type: "ok", text: `Registered source "${created.name}".` });
    } catch (err) {
      setFeedback({
        type: "err",
        text: err instanceof Error ? err.message : "Failed to register source",
      });
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="space-y-6">
      <section className="border border-[#242927] bg-[#131615] rounded-md p-5">
        <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">
          Tab 06 // Mounts, Protected Paths & Schedules
        </p>
        <h1 className="text-xl font-semibold tracking-tight mt-1">
          Storage Sources & Scan Schedules
        </h1>
        <p className="text-sm text-[#8b948f] mt-2">
          Register Unraid shares and mounted Linux/Windows host trees with per-mount I/O concurrency limits.
        </p>
      </section>

      <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
        <form
          onSubmit={handleSubmit}
          className="border border-[#242927] bg-[#131615] rounded-md p-5 space-y-4"
        >
          <h2 className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">
            Add Scan Source
          </h2>

          <label className="block space-y-1">
            <span className="font-mono text-[11px] uppercase text-[#8b948f]">
              Source Name
            </span>
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="unraid-automotive"
              className="w-full bg-[#0b0d0c] border border-[#242927] focus:border-[#f59e0b] focus:outline-none rounded px-3 py-2 text-xs font-mono text-[#f3f2ed]"
            />
          </label>

          <label className="block space-y-1">
            <span className="font-mono text-[11px] uppercase text-[#8b948f]">
              Host
            </span>
            <input
              required
              value={host}
              onChange={(e) => setHost(e.target.value)}
              placeholder="docker-vm.local"
              className="w-full bg-[#0b0d0c] border border-[#242927] focus:border-[#f59e0b] focus:outline-none rounded px-3 py-2 text-xs font-mono text-[#f3f2ed]"
            />
          </label>

          <label className="block space-y-1">
            <span className="font-mono text-[11px] uppercase text-[#8b948f]">
              Root Path
            </span>
            <input
              required
              value={rootPath}
              onChange={(e) => setRootPath(e.target.value)}
              placeholder="/mnt/automotive"
              className="w-full bg-[#0b0d0c] border border-[#242927] focus:border-[#f59e0b] focus:outline-none rounded px-3 py-2 text-xs font-mono text-[#f3f2ed]"
            />
          </label>

          <div className="grid grid-cols-2 gap-3">
            <label className="block space-y-1">
              <span className="font-mono text-[11px] uppercase text-[#8b948f]">
                I/O Workers
              </span>
              <input
                type="number"
                min={1}
                max={32}
                value={ioConcurrency}
                onChange={(e) => setIoConcurrency(e.target.value)}
                className="w-full bg-[#0b0d0c] border border-[#242927] focus:border-[#f59e0b] focus:outline-none rounded px-3 py-2 text-xs font-mono text-[#f3f2ed]"
              />
            </label>

            <label className="block space-y-1">
              <span className="font-mono text-[11px] uppercase text-[#8b948f]">
                Cron Schedule
              </span>
              <input
                value={cronSchedule}
                onChange={(e) => setCronSchedule(e.target.value)}
                placeholder="0 2 * * *"
                className="w-full bg-[#0b0d0c] border border-[#242927] focus:border-[#f59e0b] focus:outline-none rounded px-3 py-2 text-xs font-mono text-[#f3f2ed]"
              />
            </label>
          </div>

          {feedback && (
            <div
              className={`rounded px-3 py-2 font-mono text-xs border ${
                feedback.type === "ok"
                  ? "border-[#10b981]/40 bg-[#10b981]/10 text-[#10b981]"
                  : "border-[#ef4444]/40 bg-[#ef4444]/10 text-[#ef4444]"
              }`}
            >
              {feedback.text}
            </div>
          )}

          <button
            type="submit"
            disabled={submitting}
            className="w-full py-2.5 rounded bg-[#f59e0b] text-[#0b0d0c] font-mono text-xs font-semibold uppercase tracking-wider hover:bg-[#f59e0b]/90 disabled:opacity-50 transition-colors cursor-pointer"
          >
            {submitting ? "Saving..." : "Register Source"}
          </button>
        </form>

        <div className="lg:col-span-2 border border-[#242927] bg-[#131615] rounded-md overflow-hidden">
          <div className="px-5 py-3.5 border-b border-[#242927] flex items-center justify-between">
            <h2 className="font-mono text-xs uppercase tracking-widest text-[#f3f2ed]">
              Registered Sources ({sources.length})
            </h2>
            <button
              type="button"
              onClick={() => void loadSources()}
              className="font-mono text-[11px] text-[#f59e0b] hover:underline cursor-pointer"
            >
              Refresh
            </button>
          </div>

          {error ? (
            <div className="p-5 font-mono text-xs text-[#ef4444]">
              Unable to query /api/v1/sources ({error}).
            </div>
          ) : loading ? (
            <div className="p-5 font-mono text-xs text-[#8b948f]">
              Loading sources...
            </div>
          ) : sources.length === 0 ? (
            <div className="p-8 text-center font-mono text-xs text-[#8b948f]">
              No storage sources registered yet. Use the form on the left to add your first mount.
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left border-collapse">
                <thead>
                  <tr className="border-b border-[#242927] bg-[#0b0d0c] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                    <th className="py-2.5 px-4">Name</th>
                    <th className="py-2.5 px-4">Host</th>
                    <th className="py-2.5 px-4">Root Path</th>
                    <th className="py-2.5 px-4">Workers</th>
                    <th className="py-2.5 px-4">Cron</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[#242927] font-mono text-xs">
                  {sources.map((src) => (
                    <tr key={src.id} className="hover:bg-[#0b0d0c]/60">
                      <td className="py-2.5 px-4 text-[#f59e0b]">{src.name}</td>
                      <td className="py-2.5 px-4 text-[#f3f2ed]">{src.host}</td>
                      <td className="py-2.5 px-4 text-[#8b948f]">{src.root_path}</td>
                      <td className="py-2.5 px-4 tabular-nums">{src.io_concurrency}</td>
                      <td className="py-2.5 px-4 text-[#8b948f]">
                        {src.cron_schedule || "manual"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
