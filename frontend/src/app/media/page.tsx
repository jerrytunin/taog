"use client";

import { useEffect, useState } from "react";
import { FilmstripThumb } from "@/components/FilmstripThumb";
import { RemediationModal } from "@/components/RemediationModal";
import {
  cancelJob,
  fetchMediaSimilar,
  fetchSources,
  formatBytes,
  startEngineJob,
  type FileRecord,
  type JobRecord,
  type MediaSimilarResponse,
  type PerceptualCluster,
  type SourceItem,
} from "@/lib/api";
import { useTaogEvents } from "@/lib/sse";

const button = "cursor-pointer rounded border border-[#242927] bg-[#131615] px-3 py-2 text-sm hover:border-[#8b948f] disabled:cursor-not-allowed disabled:opacity-40 aria-pressed:border-[#f59e0b] aria-pressed:text-[#f59e0b]";
const panel = "space-y-4 rounded-md border border-[#242927] bg-[#131615] p-5";
const types = ["image", "video", "audio"] as const;
const PAGE_SIZE = 20;
type MediaType = typeof types[number];
type Selection = { keep: FileRecord; targets: FileRecord[] };

function Cluster({
  cluster,
  files,
  type,
  onSelect,
}: {
  cluster: PerceptualCluster;
  files: MediaSimilarResponse["files"];
  type: MediaType;
  onSelect: (selection: Selection) => void;
}) {
  const [keepId, setKeepId] = useState(cluster.anchor_file_id);
  const [selected, setSelected] = useState<number[]>([]);
  const members = cluster.file_ids.map((id) => files[id]).filter(Boolean);
  const targets = members.filter((file) => file.id !== keepId && selected.includes(file.id));
  const complete = members.length === cluster.file_ids.length;
  const badge =
    type === "audio"
      ? "Audio Duration/Tag Match"
      : cluster.hamming_distance === 0
        ? "Exact pHash · d = 0"
        : `Hamming d = ${cluster.hamming_distance}`;
  return (
    <article className={panel}>
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="break-all font-semibold">{files[cluster.anchor_file_id]?.filename || `File #${cluster.anchor_file_id}`}</h2>
        <span className="rounded bg-[#242927] px-2 py-1 font-mono text-xs">{badge}</span>
        <span className="text-sm text-[#8b948f]">
          {cluster.file_ids.length} members · {complete ? formatBytes(members.reduce((sum, f) => sum + f.size_bytes, 0)) : "Size unavailable"}
        </span>
      </header>
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {cluster.file_ids.map((id) => {
          const file = files[id];
          if (!file) return <p key={id}>File #{id} unavailable</p>;
          return (
            <div key={id} className="min-w-0 space-y-2 rounded border border-[#242927] p-3">
              <FilmstripThumb file={file} variant="card" />
              {id === cluster.anchor_file_id && <span className="font-mono text-xs text-[#f59e0b]">ANCHOR</span>}
              <h3 className="break-all font-semibold">{file.filename}</h3>
              <p className="break-all font-mono text-xs text-[#8b948f]">{file.rel_path}</p>
              <p className="text-xs">{formatBytes(file.size_bytes)} · {file.magic_mime || "Unknown MIME"}</p>
              <div className="flex flex-wrap gap-4 text-sm accent-[#f59e0b]">
                <label>
                  <input
                    type="radio"
                    name={`keep-${cluster.anchor_file_id}`}
                    checked={id === keepId}
                    onChange={() => {
                      setKeepId(id);
                      setSelected((previous) => previous.filter((target) => target !== id));
                    }}
                  /> Keep File
                </label>
                <label>
                  <input
                    type="checkbox"
                    disabled={keepId === id}
                    checked={selected.includes(id)}
                    onChange={(e) => setSelected(e.target.checked ? [...selected, id] : selected.filter((target) => target !== id))}
                  /> Target
                </label>
              </div>
            </div>
          );
        })}
      </div>
      <button
        className={button}
        disabled={!complete || !files[keepId] || !targets.length}
        onClick={() => onSelect({ keep: files[keepId], targets })}
      >
        Remediate Selected ({targets.length})
      </button>
    </article>
  );
}

export default function MediaPage() {
  const [type, setType] = useState<MediaType>("image");
  const [distance, setDistance] = useState(8);
  const [source, setSource] = useState<number>();
  const [page, setPage] = useState(0);
  const [sources, setSources] = useState<SourceItem[]>([]);
  const [data, setData] = useState<MediaSimilarResponse | null>(null);
  const [revision, refresh] = useState(0);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [selection, setSelection] = useState<Selection | null>(null);

  useEffect(() => {
    fetchSources().then((r) => setSources(r.sources)).catch((e) => setNotice(String(e)));
  }, []);

  useEffect(() => {
    let active = true;
    setData(null);
    setError("");
    fetchMediaSimilar(type, distance, source, { limit: PAGE_SIZE, offset: page * PAGE_SIZE })
      .then((r) => { if (active) setData(r); })
      .catch((e) => { if (active) setError(String(e)); });
    return () => { active = false; };
  }, [type, distance, source, page, revision]);

  const { activeJobs } = useTaogEvents({
    maxEntries: 0,
    onEvent: (entry) => {
      if (entry.event !== "job_complete" || !entry.payload || typeof entry.payload !== "object" || !("kind" in entry.payload)) return;
      const job = entry.payload as JobRecord;
      if (job.kind !== "media_similar") return;
      setBusy(false);
      if (job.status === "completed") {
        setNotice(`Media hash indexing complete${job.message ? `: ${job.message}` : "."}`);
        refresh((v) => v + 1);
      } else {
        setError(job.status === "cancelled" ? "Media hash indexing cancelled." : (job.error || "Media hash indexing failed"));
      }
    },
  });
  const runningMedia = Object.values(activeJobs).find((j) => j.kind === "media_similar");

  async function index() {
    setBusy(true);
    setNotice("");
    setError("");
    try {
      await startEngineJob("/media/similar/run", source);
      setNotice("Media hash indexing started in background — updates live over SSE.");
    } catch (e) {
      setBusy(false);
      setError(String(e));
    }
  }

  const totalClusters = data?.total ?? data?.clusters.length ?? 0;
  const startIdx = totalClusters > 0 ? page * PAGE_SIZE + 1 : 0;
  const endIdx = data ? Math.min(totalClusters, page * PAGE_SIZE + data.clusters.length) : 0;
  const hasPrev = page > 0;
  const hasNext = (page + 1) * PAGE_SIZE < totalClusters;

  return (
    <div className="space-y-5 text-[#f3f2ed]">
      <section className={panel}>
        <h1 className="text-2xl font-semibold">Perceptual Media Studio</h1>
        <div className="flex flex-wrap items-center gap-3">
          <div role="group" aria-label="Media type" className="flex gap-1">
            {types.map((t) => (
              <button
                key={t}
                className={button}
                aria-pressed={type === t}
                onClick={() => {
                  setType(t);
                  setPage(0);
                }}
              >
                {t}
              </button>
            ))}
          </div>
          <select
            aria-label="Source"
            className={button}
            disabled={busy}
            value={source ?? ""}
            onChange={(e) => {
              setSource(Number(e.target.value) || undefined);
              setPage(0);
            }}
          >
            <option value="">All Sources</option>
            {sources.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
          </select>
          {type !== "audio" && (
            <label className="grid text-xs">
              Hamming distance · {distance}
              <input
                type="range"
                className="accent-[#f59e0b]"
                min="0"
                max="16"
                value={distance}
                onChange={(e) => {
                  setDistance(Number(e.target.value));
                  setPage(0);
                }}
              />
            </label>
          )}
          {runningMedia ? (
            <button className={`${button} border-[#ef4444]/60 text-[#ef4444]`} onClick={() => void cancelJob(runningMedia.id).catch(() => {})}>
              Cancel Indexing
            </button>
          ) : (
            <button className={button} disabled={busy} onClick={() => void index()}>
              {busy ? "Starting…" : "Index Media Hashes"}
            </button>
          )}
        </div>
        {notice && <p role="status">{notice}</p>}
      </section>

      {error ? (
        <p role="alert" className="text-[#ef4444]">{error}</p>
      ) : !data ? (
        <p role="status">Loading clusters…</p>
      ) : data.clusters.length === 0 ? (
        <p>No matching clusters.</p>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-xs text-[#8b948f]">
            <span>
              Showing <span className="text-[#f3f2ed]">{startIdx.toLocaleString()}–{endIdx.toLocaleString()}</span> of{" "}
              <span className="text-[#f3f2ed]">{totalClusters.toLocaleString()}</span> cluster{totalClusters === 1 ? "" : "s"}
            </span>
            {totalClusters > PAGE_SIZE && (
              <div className="flex items-center gap-2">
                <button type="button" className={button} disabled={!hasPrev} onClick={() => setPage((p) => Math.max(0, p - 1))}>
                  Previous
                </button>
                <button type="button" className={button} disabled={!hasNext} onClick={() => setPage((p) => p + 1)}>
                  Next
                </button>
              </div>
            )}
          </div>
          {data.clusters.map((c) => (
            <Cluster key={c.anchor_file_id} cluster={c} files={data.files} type={type} onSelect={setSelection} />
          ))}
          {totalClusters > PAGE_SIZE && (
            <div className="flex items-center justify-end gap-2">
              <button type="button" className={button} disabled={!hasPrev} onClick={() => setPage((p) => Math.max(0, p - 1))}>
                Previous
              </button>
              <button type="button" className={button} disabled={!hasNext} onClick={() => setPage((p) => p + 1)}>
                Next
              </button>
            </div>
          )}
        </>
      )}

      {selection && (
        <RemediationModal
          open
          title="Remediate selected media"
          keepFile={selection.keep}
          targets={selection.targets}
          onClose={() => setSelection(null)}
          onCompleted={() => refresh((v) => v + 1)}
        />
      )}
    </div>
  );
}
