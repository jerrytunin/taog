"use client";

import { useEffect, useMemo, useState } from "react";
import { fetchTreemap, formatBytes, type TreemapNode } from "@/lib/api";
import { squarify } from "./squarify";

type TileKind = "dir" | "other" | "files";

interface Tile {
  node: TreemapNode;
  kind: TileKind;
}

interface Crumb {
  label: string;
  path: string;
}

// Full static class strings so Tailwind's scanner picks them up.
const tilePalette = [
  { tile: "bg-[#f59e0b]/20 border-[#f59e0b]/60 hover:bg-[#f59e0b]/35", text: "text-[#f59e0b]", dot: "bg-[#f59e0b]" },
  { tile: "bg-[#10b981]/20 border-[#10b981]/60 hover:bg-[#10b981]/35", text: "text-[#10b981]", dot: "bg-[#10b981]" },
  { tile: "bg-[#06b6d4]/20 border-[#06b6d4]/60 hover:bg-[#06b6d4]/35", text: "text-[#06b6d4]", dot: "bg-[#06b6d4]" },
  { tile: "bg-[#f3f2ed]/10 border-[#f3f2ed]/40 hover:bg-[#f3f2ed]/20", text: "text-[#f3f2ed]", dot: "bg-[#f3f2ed]" },
];
const mutedTile = { tile: "bg-[#8b948f]/10 border-[#8b948f]/40 hover:bg-[#8b948f]/20", text: "text-[#8b948f]", dot: "bg-[#8b948f]" };

const VIEW_W = 1600;
const VIEW_H = 640;

function percent(part: number, whole: number): string {
  if (whole <= 0) return "0.0%";
  return `${((part / whole) * 100).toFixed(1)}%`;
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
    tiles.push({
      kind: "files",
      node: {
        name: "(files in this directory)",
        path: node.path,
        total_bytes: directBytes,
        file_count: Math.max(0, node.file_count - childFiles),
      },
    });
  }
  return tiles;
}

function styleFor(tile: Tile, index: number) {
  return tile.kind === "dir" ? tilePalette[index % tilePalette.length] : mutedTile;
}

export function TreemapExplorer({ sourceId, reloadKey }: { sourceId?: number; reloadKey: number }) {
  const [rootPath, setRootPath] = useState("");
  const [node, setNode] = useState<TreemapNode | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [hovered, setHovered] = useState<Tile | null>(null);
  const [selected, setSelected] = useState<Tile | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    fetchTreemap({ sourceId, rootPath: rootPath || undefined, maxDepth: 4 })
      .then((result) => {
        if (cancelled) return;
        setNode(result);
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
  }, [sourceId, rootPath, reloadKey]);

  const tiles = useMemo(() => (node ? buildTiles(node) : []), [node]);
  const layout = useMemo(
    () => squarify(tiles.map((tile, index) => ({ tile, index })), (entry) => entry.tile.node.total_bytes, VIEW_W, VIEW_H),
    [tiles],
  );
  const table = useMemo(
    () => tiles.map((tile, index) => ({ tile, index })).sort((a, b) => b.tile.node.total_bytes - a.tile.node.total_bytes),
    [tiles],
  );
  const crumbs = crumbsFor(node?.path ?? rootPath);
  const focus = hovered ?? selected;

  function drill(tile: Tile) {
    if (tile.kind !== "dir") {
      setSelected(tile);
      return;
    }
    setRootPath(tile.node.path);
  }

  return (
    <section className="space-y-3 rounded-md border border-[#242927] bg-[#131615] p-5" aria-labelledby="treemap-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">Proportional Treemap</p>
          <h2 id="treemap-heading" className="text-base font-semibold">Directory Size Explorer</h2>
        </div>
        {loading && <span role="status" className="font-mono text-xs text-[#8b948f]">Loading treemap…</span>}
      </div>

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
                onClick={() => setRootPath(crumb.path)}
                className={`rounded px-1.5 py-0.5 ${last ? "bg-[#242927] text-[#f3f2ed]" : "text-[#06b6d4] hover:bg-[#242927]"}`}
              >
                {crumb.label}
              </button>
            </span>
          );
        })}
        {rootPath && (
          <button
            type="button"
            onClick={() => setRootPath("")}
            className="ml-2 rounded border border-[#242927] px-2 py-0.5 text-[#8b948f] hover:border-[#8b948f] hover:text-[#f3f2ed]"
          >
            Reset to root
          </button>
        )}
      </nav>

      {error ? (
        <div role="alert" className="space-y-2 rounded border border-[#ef4444]/40 bg-[#ef4444]/10 p-4 text-sm text-[#ef4444]">
          <p>{error}</p>
          {rootPath && (
            <button type="button" onClick={() => setRootPath("")} className="rounded border border-[#ef4444]/50 px-2 py-1 text-xs hover:bg-[#ef4444]/10">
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
          {/* Inspector bar */}
          <div className="flex min-h-[3.25rem] flex-wrap items-center gap-x-6 gap-y-1 rounded border border-[#242927] bg-[#0b0d0c] px-4 py-2 font-mono text-xs" aria-live="polite">
            {focus && node ? (
              <>
                <span className="font-semibold text-[#f3f2ed]">{focus.node.name}</span>
                <span className="break-all text-[#8b948f]">{focus.node.path}</span>
                <span className="text-[#f59e0b]">{formatBytes(focus.node.total_bytes)}</span>
                <span className="text-[#06b6d4]">{percent(focus.node.total_bytes, node.total_bytes)} of parent</span>
                <span className="text-[#10b981]">{focus.node.file_count.toLocaleString()} files</span>
              </>
            ) : node ? (
              <>
                <span className="font-semibold text-[#f3f2ed]">{node.name}</span>
                <span className="break-all text-[#8b948f]">{node.path}</span>
                <span className="text-[#f59e0b]">{formatBytes(node.total_bytes)}</span>
                <span className="text-[#10b981]">{node.file_count.toLocaleString()} files</span>
                <span className="text-[#8b948f]">Hover a block to inspect · click a directory to drill down</span>
              </>
            ) : (
              <span className="text-[#8b948f]">—</span>
            )}
          </div>

          {/* Visual treemap */}
          <div
            className={`relative w-full overflow-hidden rounded border border-[#242927] bg-[#0b0d0c] ${loading ? "opacity-60" : ""}`}
            style={{ aspectRatio: `${VIEW_W} / ${VIEW_H}` }}
            onMouseLeave={() => setHovered(null)}
          >
            {layout.length === 0 && !loading && (
              <p className="absolute inset-0 flex items-center justify-center text-sm text-[#8b948f]">No child directories.</p>
            )}
            {layout.map(({ item: { tile, index }, x, y, w, h }) => {
              const style = styleFor(tile, index);
              const isSelected = selected?.node.path === tile.node.path && selected.kind === tile.kind;
              const roomy = w > 110 && h > 60;
              const tiny = w < 40 || h < 24;
              return (
                <button
                  key={`${tile.kind}:${tile.node.path}`}
                  type="button"
                  onMouseEnter={() => setHovered(tile)}
                  onFocus={() => setHovered(tile)}
                  onBlur={() => setHovered(null)}
                  onClick={() => drill(tile)}
                  title={`${tile.node.path} · ${formatBytes(tile.node.total_bytes)}`}
                  aria-label={`${tile.node.name}, ${formatBytes(tile.node.total_bytes)}, ${percent(tile.node.total_bytes, node?.total_bytes ?? 0)} of parent${tile.kind === "dir" ? ", open directory" : ""}`}
                  className={`absolute overflow-hidden border text-left transition-colors ${style.tile} ${tile.kind === "dir" ? "cursor-pointer" : "cursor-default"} ${isSelected ? "ring-2 ring-inset ring-[#f3f2ed]" : ""}`}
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

          {/* Synchronized child table */}
          <div className="max-h-80 overflow-auto rounded border border-[#242927]">
            <table className="w-full text-left text-sm">
              <thead className="sticky top-0 bg-[#131615] font-mono text-[11px] uppercase tracking-wider text-[#8b948f]">
                <tr>
                  <th scope="col" className="p-2">Directory</th>
                  <th scope="col" className="p-2 text-right">Size</th>
                  <th scope="col" className="p-2 text-right">Share</th>
                  <th scope="col" className="p-2 text-right">Files</th>
                </tr>
              </thead>
              <tbody>
                {table.length === 0 && (
                  <tr><td colSpan={4} className="p-4 text-center text-[#8b948f]">No child directories.</td></tr>
                )}
                {table.map(({ tile, index }) => {
                  const style = styleFor(tile, index);
                  const active = focus?.node.path === tile.node.path && focus.kind === tile.kind;
                  const share = node && node.total_bytes > 0 ? (tile.node.total_bytes / node.total_bytes) * 100 : 0;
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
                          disabled={tile.kind !== "dir"}
                          className="flex items-center gap-2 text-left font-mono text-xs enabled:hover:text-[#06b6d4] disabled:cursor-default"
                        >
                          <span className={`h-2 w-2 shrink-0 rounded-sm ${style.dot}`} aria-hidden="true" />
                          <span className="break-all">{tile.node.name}</span>
                        </button>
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
