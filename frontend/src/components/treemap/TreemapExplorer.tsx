"use client";

import { useEffect, useMemo, useState } from "react";
import { fetchDirectoryFiles, fetchTreemap, formatBytes, type FileRecord, type TreemapNode } from "@/lib/api";
import { squarify } from "./squarify";

type TileKind = "dir" | "other" | "files";
type ColorMode = "tier" | "density" | "classic";

interface Tile {
  node: TreemapNode;
  kind: TileKind;
}

interface Crumb {
  label: string;
  path: string;
}

interface TileStyle {
  tile: string;
  text: string;
  dot: string;
}

// Full static class strings so Tailwind's scanner keeps every utility.
const classicPalette: TileStyle[] = [
  { tile: "bg-[#f59e0b]/20 border-[#f59e0b]/60 hover:bg-[#f59e0b]/35", text: "text-[#f59e0b]", dot: "bg-[#f59e0b]" },
  { tile: "bg-[#10b981]/20 border-[#10b981]/60 hover:bg-[#10b981]/35", text: "text-[#10b981]", dot: "bg-[#10b981]" },
  { tile: "bg-[#06b6d4]/20 border-[#06b6d4]/60 hover:bg-[#06b6d4]/35", text: "text-[#06b6d4]", dot: "bg-[#06b6d4]" },
  { tile: "bg-[#f3f2ed]/10 border-[#f3f2ed]/40 hover:bg-[#f3f2ed]/20", text: "text-[#f3f2ed]", dot: "bg-[#f3f2ed]" },
];
const tierStyles: Record<string, TileStyle> = {
  Hot: { tile: "bg-[#ef4444]/20 border-[#ef4444]/60 hover:bg-[#ef4444]/35", text: "text-[#ef4444]", dot: "bg-[#ef4444]" },
  Warm: { tile: "bg-[#f59e0b]/20 border-[#f59e0b]/60 hover:bg-[#f59e0b]/35", text: "text-[#f59e0b]", dot: "bg-[#f59e0b]" },
  Cold: { tile: "bg-[#06b6d4]/20 border-[#06b6d4]/60 hover:bg-[#06b6d4]/35", text: "text-[#06b6d4]", dot: "bg-[#06b6d4]" },
  Frozen: { tile: "bg-[#8b948f]/15 border-[#8b948f]/50 hover:bg-[#8b948f]/25", text: "text-[#f3f2ed]", dot: "bg-[#8b948f]" },
};
const densityStyles = {
  huge: { tile: "bg-[#f59e0b]/20 border-[#f59e0b]/60 hover:bg-[#f59e0b]/35", text: "text-[#f59e0b]", dot: "bg-[#f59e0b]" },
  medium: { tile: "bg-[#06b6d4]/20 border-[#06b6d4]/60 hover:bg-[#06b6d4]/35", text: "text-[#06b6d4]", dot: "bg-[#06b6d4]" },
  small: { tile: "bg-[#10b981]/20 border-[#10b981]/60 hover:bg-[#10b981]/35", text: "text-[#10b981]", dot: "bg-[#10b981]" },
  tiny: { tile: "bg-[#ef4444]/20 border-[#ef4444]/60 hover:bg-[#ef4444]/35", text: "text-[#ef4444]", dot: "bg-[#ef4444]" },
};
const mutedTile: TileStyle = {
  tile: "bg-[#8b948f]/10 border-[#8b948f]/40 hover:bg-[#8b948f]/20",
  text: "text-[#8b948f]",
  dot: "bg-[#8b948f]",
};

const VIEW_W = 1600;
const VIEW_H = 640;

function percent(part: number, whole: number): string {
  if (whole <= 0) return "0.0%";
  return `${((part / whole) * 100).toFixed(1)}%`;
}

function dominantTier(hot: number, warm: number, cold: number, frozen: number): string {
  const pairs: [string, number][] = [
    ["Hot", hot],
    ["Warm", warm],
    ["Cold", cold],
    ["Frozen", frozen],
  ];
  let best: [string, number] = ["Frozen", 0];
  for (const p of pairs) {
    if (p[1] > best[1]) best = p;
  }
  return best[0];
}

function crumbsFor(path: string): Crumb[] {
  const root: Crumb = { label: ".", path: "" };
  if (!path || path === "." || path === "/") return [root];
  const absolute = path.startsWith("/");
  const segments = path.split("/").filter(Boolean);
  return [
    root,
    ...segments.map((segment, index) => ({
      label: segment,
      path: `${absolute ? "/" : ""}${segments.slice(0, index + 1).join("/")}`,
    })),
  ];
}

function findNodeWithinDepth(root: TreemapNode, targetPath: string, maxUsableDepth = 3): TreemapNode | null {
  const wanted = !targetPath || targetPath === "." ? root.path : targetPath;
  const walk = (curr: TreemapNode, depth: number): TreemapNode | null => {
    if (curr.path === wanted) return depth <= maxUsableDepth ? curr : null;
    if (depth >= maxUsableDepth || !curr.children?.length) return null;
    for (const child of curr.children) {
      if (child.name === "(other)") continue;
      const found = walk(child, depth + 1);
      if (found) return found;
    }
    return null;
  };
  return walk(root, 0);
}

function buildTiles(node: TreemapNode): Tile[] {
  const children = node.children ?? [];
  const tiles: Tile[] = children.map((child) => ({
    node: child,
    kind: child.name === "(other)" ? "other" : "dir",
  }));
  const childBytes = children.reduce((sum, child) => sum + child.total_bytes, 0);
  const childFiles = children.reduce((sum, child) => sum + child.file_count, 0);
  const directBytes = node.total_bytes - childBytes;
  if (directBytes > 0) {
    const childHot = children.reduce((sum, c) => sum + (c.hot_bytes ?? 0), 0);
    const childWarm = children.reduce((sum, c) => sum + (c.warm_bytes ?? 0), 0);
    const childCold = children.reduce((sum, c) => sum + (c.cold_bytes ?? 0), 0);
    const childFrozen = children.reduce((sum, c) => sum + (c.frozen_bytes ?? 0), 0);
    const hot = Math.max(0, (node.hot_bytes ?? 0) - childHot);
    const warm = Math.max(0, (node.warm_bytes ?? 0) - childWarm);
    const cold = Math.max(0, (node.cold_bytes ?? 0) - childCold);
    const frozen = Math.max(0, (node.frozen_bytes ?? 0) - childFrozen);
    tiles.push({
      kind: "files",
      node: {
        name: "(files in this directory)",
        path: node.path,
        total_bytes: directBytes,
        file_count: Math.max(0, node.file_count - childFiles),
        hot_bytes: hot,
        warm_bytes: warm,
        cold_bytes: cold,
        frozen_bytes: frozen,
        dominant_tier: dominantTier(hot, warm, cold, frozen),
      },
    });
  }
  return tiles;
}

function styleFor(tile: Tile, index: number, mode: ColorMode): TileStyle {
  if (tile.kind === "other") return mutedTile;
  if (mode === "tier") {
    const tier = tile.node.dominant_tier ?? "Frozen";
    return tierStyles[tier] ?? tierStyles.Frozen;
  }
  if (mode === "density") {
    const avg = tile.node.file_count > 0 ? tile.node.total_bytes / tile.node.file_count : 0;
    if (avg >= 100 * 1024 * 1024) return densityStyles.huge;
    if (avg >= 1024 * 1024) return densityStyles.medium;
    if (avg >= 10 * 1024) return densityStyles.small;
    return densityStyles.tiny;
  }
  return tile.kind === "dir" ? classicPalette[index % classicPalette.length] : mutedTile;
}

function tierSummary(node: TreemapNode): string | null {
  const total = (node.hot_bytes ?? 0) + (node.warm_bytes ?? 0) + (node.cold_bytes ?? 0) + (node.frozen_bytes ?? 0);
  if (total <= 0) return null;
  const parts: string[] = [];
  if ((node.hot_bytes ?? 0) > 0) parts.push(`Hot ${percent(node.hot_bytes ?? 0, total)}`);
  if ((node.warm_bytes ?? 0) > 0) parts.push(`Warm ${percent(node.warm_bytes ?? 0, total)}`);
  if ((node.cold_bytes ?? 0) > 0) parts.push(`Cold ${percent(node.cold_bytes ?? 0, total)}`);
  if ((node.frozen_bytes ?? 0) > 0) parts.push(`Frozen ${percent(node.frozen_bytes ?? 0, total)}`);
  return parts.join(" · ");
}

export function TreemapExplorer({
  sourceId,
  reloadKey,
  onInspectFile,
}: {
  sourceId?: number;
  reloadKey: number;
  onInspectFile?: (fileId: number) => void;
}) {
  const [rootTree, setRootTree] = useState<TreemapNode | null>(null);
  const [deepTree, setDeepTree] = useState<{ basePath: string; tree: TreemapNode } | null>(null);
  const [viewPath, setViewPath] = useState("");
  const [colorMode, setColorMode] = useState<ColorMode>("tier");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [hovered, setHovered] = useState<Tile | null>(null);
  const [selected, setSelected] = useState<Tile | null>(null);

  const [directOpen, setDirectOpen] = useState(false);
  const [directFiles, setDirectFiles] = useState<FileRecord[] | null>(null);
  const [directTotal, setDirectTotal] = useState(0);
  const [directLoading, setDirectLoading] = useState(false);
  const [directError, setDirectError] = useState<string | null>(null);

  // Fetch initial 4-level subtree once per (sourceId, reloadKey).
  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    setDeepTree(null);
    fetchTreemap({ sourceId, maxDepth: 4 })
      .then((result) => {
        if (cancelled) return;
        setRootTree(result);
        setViewPath("");
        setHovered(null);
        setSelected(null);
      })
      .catch((cause: unknown) => {
        if (!cancelled) setError(cause instanceof Error ? cause.message : "Failed to load treemap");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sourceId, reloadKey]);

  // Reset direct-file inspection whenever the directory changes.
  useEffect(() => {
    setDirectOpen(false);
    setDirectFiles(null);
    setDirectTotal(0);
    setDirectError(null);
  }, [sourceId, reloadKey, viewPath]);

  const localNode = useMemo(() => {
    if (!rootTree) return null;
    if (!viewPath || viewPath === "." || viewPath === rootTree.path) return rootTree;
    const fromRoot = findNodeWithinDepth(rootTree, viewPath, 3);
    if (fromRoot) return fromRoot;
    if (deepTree) {
      const fromDeep = findNodeWithinDepth(deepTree.tree, viewPath, 3);
      if (fromDeep) return fromDeep;
    }
    return null;
  }, [rootTree, deepTree, viewPath]);

  // Only hit the network when drilling deeper than the cached 4-level subtree.
  useEffect(() => {
    if (!rootTree || !viewPath || localNode) return;
    let cancelled = false;
    setLoading(true);
    setError(null);
    fetchTreemap({ sourceId, rootPath: viewPath, maxDepth: 4 })
      .then((result) => {
        if (cancelled) return;
        setDeepTree({ basePath: viewPath, tree: result });
        setHovered(null);
        setSelected(null);
      })
      .catch((cause: unknown) => {
        if (!cancelled) setError(cause instanceof Error ? cause.message : "Failed to load treemap");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sourceId, rootTree, viewPath, localNode]);

  const node = localNode ?? (deepTree && deepTree.basePath === viewPath ? deepTree.tree : null);
  const tiles = useMemo(() => (node ? buildTiles(node) : []), [node]);
  const layout = useMemo(
    () => squarify(tiles.map((tile, index) => ({ tile, index })), (entry) => entry.tile.node.total_bytes, VIEW_W, VIEW_H),
    [tiles],
  );
  const table = useMemo(
    () => tiles.map((tile, index) => ({ tile, index })).sort((a, b) => b.tile.node.total_bytes - a.tile.node.total_bytes),
    [tiles],
  );
  const directTile = tiles.find((t) => t.kind === "files");
  const crumbs = crumbsFor(node?.path ?? viewPath);
  const focus = hovered ?? selected;

  async function loadDirectFiles(targetDir: string) {
    setDirectOpen(true);
    setDirectLoading(true);
    setDirectError(null);
    try {
      const res = await fetchDirectoryFiles({ sourceId, dirPath: targetDir, limit: 50 });
      setDirectFiles(res.files);
      setDirectTotal(res.total);
    } catch (cause) {
      setDirectError(cause instanceof Error ? cause.message : "Failed to load direct files");
      setDirectFiles([]);
    } finally {
      setDirectLoading(false);
    }
  }

  function drill(tile: Tile) {
    if (tile.kind === "dir") {
      setHovered(null);
      setSelected(null);
      setViewPath(tile.node.path);
      return;
    }
    setSelected(tile);
    if (tile.kind === "files" && tile.node.path !== "/") {
      void loadDirectFiles(tile.node.path);
    }
  }

  return (
    <section className="space-y-3 rounded-md border border-[#242927] bg-[#131615] p-5" aria-labelledby="treemap-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">Proportional Treemap</p>
          <h2 id="treemap-heading" className="text-base font-semibold">Directory Size Explorer</h2>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <div role="group" aria-label="Treemap color mode" className="flex rounded border border-[#242927] p-0.5 font-mono text-[11px]">
            {([
              { id: "tier", label: "Age Tier" },
              { id: "density", label: "Avg Size" },
              { id: "classic", label: "Classic" },
            ] as const).map((opt) => (
              <button
                key={opt.id}
                type="button"
                aria-pressed={colorMode === opt.id}
                onClick={() => setColorMode(opt.id)}
                className={`cursor-pointer rounded px-2.5 py-1 ${colorMode === opt.id ? "bg-[#f59e0b] font-semibold text-[#0b0d0c]" : "text-[#8b948f] hover:text-[#f3f2ed]"}`}
              >
                {opt.label}
              </button>
            ))}
          </div>
          {loading && <span role="status" className="font-mono text-xs text-[#8b948f]">Loading…</span>}
        </div>
      </div>

      {colorMode !== "classic" && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 font-mono text-[11px] text-[#8b948f]">
          {colorMode === "tier" ? (
            <>
              <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-sm bg-[#ef4444]" />Hot (&lt;30d)</span>
              <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-sm bg-[#f59e0b]" />Warm (1–6m)</span>
              <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-sm bg-[#06b6d4]" />Cold (6m–2y)</span>
              <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-sm bg-[#8b948f]" />Frozen (&gt;2y)</span>
            </>
          ) : (
            <>
              <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-sm bg-[#f59e0b]" />≥ 100 MiB avg</span>
              <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-sm bg-[#06b6d4]" />1–100 MiB avg</span>
              <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-sm bg-[#10b981]" />10 KiB–1 MiB avg</span>
              <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-sm bg-[#ef4444]" />&lt; 10 KiB avg (tiny files)</span>
            </>
          )}
        </div>
      )}

      <nav aria-label="Treemap breadcrumb" className="flex flex-wrap items-center gap-1 font-mono text-xs">
        {crumbs.map((crumb, index) => {
          const last = index === crumbs.length - 1;
          return (
            <span key={crumb.path || "root"} className="flex items-center gap-1">
              {index > 0 && <span className="text-[#8b948f]">/</span>}
              <button
                type="button"
                disabled={last}
                aria-current={last ? "page" : undefined}
                onClick={() => {
                  setHovered(null);
                  setSelected(null);
                  setViewPath(crumb.path);
                }}
                className={`cursor-pointer rounded px-1.5 py-0.5 ${last ? "cursor-default bg-[#242927] text-[#f3f2ed]" : "text-[#06b6d4] hover:bg-[#242927]"}`}
              >
                {crumb.label}
              </button>
            </span>
          );
        })}
        {viewPath && (
          <button
            type="button"
            onClick={() => {
              setHovered(null);
              setSelected(null);
              setViewPath("");
            }}
            className="ml-2 cursor-pointer rounded border border-[#242927] px-2 py-0.5 text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed]"
          >
            Reset to root
          </button>
        )}
      </nav>

      {error ? (
        <div role="alert" className="space-y-2 rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-4 text-sm text-[#ef4444]">
          <p>{error}</p>
          {viewPath && (
            <button type="button" onClick={() => setViewPath("")} className="cursor-pointer rounded border border-[#ef4444]/50 px-2 py-1 text-xs hover:bg-[#ef4444]/10">
              Return to root
            </button>
          )}
        </div>
      ) : node && node.total_bytes === 0 ? (
        <div className="rounded border border-dashed border-[#242927] p-8 text-center text-sm text-[#8b948f]">
          No indexed bytes under this directory yet. Run a scan from the Sources tab to populate the treemap.
        </div>
      ) : (
        <>
          <div className="flex min-h-[3.5rem] flex-wrap items-center justify-between gap-2 rounded border border-[#242927] bg-[#0b0d0c] px-4 py-2 font-mono text-xs" aria-live="polite">
            <div className="flex flex-wrap items-center gap-x-5 gap-y-1">
              {focus && node ? (
                <>
                  <span className="font-semibold text-[#f3f2ed]">{focus.node.name}</span>
                  <span className="break-all text-[#8b948f]">{focus.node.path}</span>
                  <span className="text-[#f59e0b]">{formatBytes(focus.node.total_bytes)}</span>
                  <span className="text-[#06b6d4]">{percent(focus.node.total_bytes, node.total_bytes)} of parent</span>
                  <span className="text-[#10b981]">{focus.node.file_count.toLocaleString()} files</span>
                  {focus.node.dominant_tier && (
                    <span className="text-[#8b948f]">
                      {focus.node.dominant_tier}
                      {tierSummary(focus.node) ? ` (${tierSummary(focus.node)})` : ""}
                    </span>
                  )}
                </>
              ) : node ? (
                <>
                  <span className="font-semibold text-[#f3f2ed]">{node.name}</span>
                  <span className="break-all text-[#8b948f]">{node.path}</span>
                  <span className="text-[#f59e0b]">{formatBytes(node.total_bytes)}</span>
                  <span className="text-[#10b981]">{node.file_count.toLocaleString()} files</span>
                  {tierSummary(node) && <span className="text-[#8b948f]">{tierSummary(node)}</span>}
                </>
              ) : (
                <span className="text-[#8b948f]">—</span>
              )}
            </div>
            {node && directTile && directTile.node.file_count > 0 && node.path !== "/" && (
              <button
                type="button"
                onClick={() => (directOpen ? setDirectOpen(false) : void loadDirectFiles(node.path))}
                className="shrink-0 cursor-pointer rounded border border-[#242927] px-2.5 py-1 text-[11px] text-[#06b6d4] hover:border-[#06b6d4]"
              >
                {directOpen ? "Hide Direct Files" : `Direct Files (${directTile.node.file_count.toLocaleString()})`}
              </button>
            )}
          </div>

          <div
            className={`relative w-full overflow-hidden rounded border border-[#242927] bg-[#0b0d0c] ${loading ? "opacity-60" : ""}`}
            style={{ aspectRatio: `${VIEW_W} / ${VIEW_H}` }}
            onMouseLeave={() => setHovered(null)}
          >
            {layout.length === 0 && !loading && (
              <p className="absolute inset-0 flex items-center justify-center text-sm text-[#8b948f]">No child directories.</p>
            )}
            {layout.map(({ item: { tile, index }, x, y, w, h }) => {
              const style = styleFor(tile, index, colorMode);
              const isSelected = selected?.node.path === tile.node.path && selected.kind === tile.kind;
              const roomy = w > 110 && h > 60;
              const tiny = w < 40 || h < 24;
              const avg = tile.node.file_count > 0 ? tile.node.total_bytes / tile.node.file_count : 0;
              return (
                <button
                  key={`${tile.kind}:${tile.node.path}`}
                  type="button"
                  onMouseEnter={() => setHovered(tile)}
                  onFocus={() => setHovered(tile)}
                  onBlur={() => setHovered(null)}
                  onClick={() => drill(tile)}
                  title={`${tile.node.path} · ${formatBytes(tile.node.total_bytes)} · avg ${formatBytes(avg)}${tile.node.dominant_tier ? ` · ${tile.node.dominant_tier}` : ""}`}
                  aria-label={`${tile.node.name}, ${formatBytes(tile.node.total_bytes)}, ${percent(tile.node.total_bytes, node?.total_bytes ?? 0)} of parent${tile.kind === "dir" ? ", open directory" : tile.kind === "files" ? ", inspect direct files" : ""}`}
                  className={`absolute overflow-hidden border text-left transition-colors ${style.tile} ${tile.kind === "dir" || tile.kind === "files" ? "cursor-pointer" : "cursor-default"} ${isSelected ? "ring-2 ring-inset ring-[#f3f2ed]" : ""}`}
                  style={{
                    left: `${(x / VIEW_W) * 100}%`,
                    top: `${(y / VIEW_H) * 100}%`,
                    width: `${(w / VIEW_W) * 100}%`,
                    height: `${(h / VIEW_H) * 100}%`,
                  }}
                >
                  {!tiny && (
                    <span className="block p-1.5 font-mono leading-tight">
                      <span className={`block truncate text-[11px] font-semibold ${style.text}`}>{tile.node.name}</span>
                      {roomy && (
                        <span className="block truncate text-[10px] text-[#f3f2ed]/80">
                          {formatBytes(tile.node.total_bytes)} · {percent(tile.node.total_bytes, node?.total_bytes ?? 0)}
                        </span>
                      )}
                    </span>
                  )}
                </button>
              );
            })}
          </div>

          {directOpen && node && (
            <div className="space-y-2 rounded border border-[#242927] bg-[#0b0d0c] p-3">
              <div className="flex items-center justify-between gap-2 font-mono text-xs">
                <span className="text-[#06b6d4]">
                  Direct files in <span className="text-[#f3f2ed]">{node.path}</span>
                  {directTotal > 0 && ` (${directFiles?.length ?? 0} of ${directTotal.toLocaleString()} largest)`}
                </span>
                <button
                  type="button"
                  onClick={() => setDirectOpen(false)}
                  className="cursor-pointer rounded border border-[#242927] px-2 py-0.5 text-[11px] text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed]"
                >
                  Close
                </button>
              </div>
              {directLoading ? (
                <p role="status" className="font-mono text-xs text-[#8b948f]">Loading direct files…</p>
              ) : directError ? (
                <p role="alert" className="font-mono text-xs text-[#ef4444]">{directError}</p>
              ) : !directFiles || directFiles.length === 0 ? (
                <p className="font-mono text-xs text-[#8b948f]">No direct files in this directory.</p>
              ) : (
                <div className="max-h-60 overflow-auto rounded border border-[#242927]">
                  <table className="w-full text-left text-xs">
                    <thead className="sticky top-0 bg-[#131615] font-mono text-[10px] uppercase tracking-wider text-[#8b948f]">
                      <tr>
                        <th scope="col" className="p-2">Filename</th>
                        <th scope="col" className="hidden p-2 sm:table-cell">Type</th>
                        <th scope="col" className="p-2 text-right">Size</th>
                      </tr>
                    </thead>
                    <tbody>
                      {directFiles.map((file) => (
                        <tr key={file.id} className="border-t border-[#242927] hover:bg-[#242927]/40">
                          <td className="p-2">
                            {onInspectFile ? (
                              <button
                                type="button"
                                onClick={() => onInspectFile(file.id)}
                                className="cursor-pointer break-all text-left font-mono text-[#f3f2ed] hover:text-[#f59e0b] hover:underline"
                              >
                                {file.filename}
                              </button>
                            ) : (
                              <span className="break-all font-mono text-[#f3f2ed]">{file.filename}</span>
                            )}
                          </td>
                          <td className="hidden whitespace-nowrap p-2 font-mono text-[#8b948f] sm:table-cell">
                            {file.magic_mime || file.ext || "—"}
                          </td>
                          <td className="whitespace-nowrap p-2 text-right font-mono tabular-nums text-[#f59e0b]">
                            {formatBytes(file.size_bytes)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          )}

          <div className="max-h-80 overflow-auto rounded border border-[#242927]">
            <table className="w-full text-left text-sm">
              <thead className="sticky top-0 bg-[#131615] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                <tr>
                  <th scope="col" className="p-2">Directory</th>
                  <th scope="col" className="hidden p-2 md:table-cell">Dominant Tier</th>
                  <th scope="col" className="p-2 text-right">Size</th>
                  <th scope="col" className="p-2 text-right">Share</th>
                  <th scope="col" className="p-2 text-right">Files</th>
                </tr>
              </thead>
              <tbody>
                {table.length === 0 && (
                  <tr><td colSpan={5} className="p-4 text-center text-[#8b948f]">No child directories.</td></tr>
                )}
                {table.map(({ tile, index }) => {
                  const style = styleFor(tile, index, colorMode);
                  const active = focus?.node.path === tile.node.path && focus.kind === tile.kind;
                  const share = node && node.total_bytes > 0 ? (tile.node.total_bytes / node.total_bytes) * 100 : 0;
                  const tierLabel = tile.node.dominant_tier ?? "—";
                  return (
                    <tr
                      key={`${tile.kind}:${tile.node.path}`}
                      onMouseEnter={() => setHovered(tile)}
                      onMouseLeave={() => setHovered(null)}
                      className={`border-t border-[#242927] ${active ? "bg-[#242927]/60" : "hover:bg-[#242927]/40"}`}
                    >
                      <td className="p-2">
                        <button
                          type="button"
                          onClick={() => drill(tile)}
                          disabled={tile.kind === "other"}
                          className="flex items-center gap-2 text-left font-mono text-xs enabled:cursor-pointer enabled:hover:text-[#06b6d4] disabled:cursor-default"
                        >
                          <span className={`h-2 w-2 shrink-0 rounded-sm ${style.dot}`} aria-hidden="true" />
                          <span className="break-all">{tile.node.name}</span>
                        </button>
                      </td>
                      <td className="hidden whitespace-nowrap p-2 font-mono text-xs text-[#8b948f] md:table-cell">
                        {tierLabel}
                      </td>
                      <td className="whitespace-nowrap p-2 text-right font-mono text-xs tabular-nums">{formatBytes(tile.node.total_bytes)}</td>
                      <td className="p-2 text-right">
                        <div className="flex items-center justify-end gap-2">
                          <div className="hidden h-1.5 w-20 overflow-hidden rounded bg-[#242927] sm:block" aria-hidden="true">
                            <div className={`h-full ${style.dot}`} style={{ width: `${share}%` }} />
                          </div>
                          <span className="w-14 font-mono text-xs tabular-nums text-[#8b948f]">{share.toFixed(1)}%</span>
                        </div>
                      </td>
                      <td className="whitespace-nowrap p-2 text-right font-mono text-xs tabular-nums text-[#8b948f]">{tile.node.file_count.toLocaleString()}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </>
      )}
    </section>
  );
}
