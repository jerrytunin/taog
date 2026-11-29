export interface TreemapRect<T> {
  item: T;
  x: number;
  y: number;
  w: number;
  h: number;
}

interface Weighted<T> {
  item: T;
  area: number;
}

function worstAspect<T>(row: Weighted<T>[], side: number): number {
  let sum = 0;
  let max = 0;
  let min = Infinity;
  for (const { area } of row) {
    sum += area;
    if (area > max) max = area;
    if (area < min) min = area;
  }
  if (sum === 0 || min === 0) return Infinity;
  const side2 = side * side;
  const sum2 = sum * sum;
  return Math.max((side2 * max) / sum2, sum2 / (side2 * min));
}

/**
 * Squarified treemap layout (Bruls, Huizing & van Wijk). Returns rectangles in the
 * same units as `width`/`height`; items with non-positive values are omitted.
 */
export function squarify<T>(
  items: T[],
  value: (item: T) => number,
  width: number,
  height: number,
): TreemapRect<T>[] {
  const positive = items
    .map((item) => ({ item, value: Math.max(0, value(item)) }))
    .filter((entry) => entry.value > 0)
    .sort((a, b) => b.value - a.value);
  const total = positive.reduce((sum, entry) => sum + entry.value, 0);
  if (total === 0 || width <= 0 || height <= 0) return [];

  const scale = (width * height) / total;
  const queue: Weighted<T>[] = positive.map((entry) => ({ item: entry.item, area: entry.value * scale }));
  const out: TreemapRect<T>[] = [];
  const free = { x: 0, y: 0, w: width, h: height };

  const placeRow = (row: Weighted<T>[]) => {
    const rowArea = row.reduce((sum, entry) => sum + entry.area, 0);
    if (free.w >= free.h) {
      // Lay the row out as a column on the left edge.
      const colW = free.h > 0 ? rowArea / free.h : 0;
      let y = free.y;
      for (const entry of row) {
        const h = colW > 0 ? entry.area / colW : 0;
        out.push({ item: entry.item, x: free.x, y, w: colW, h });
        y += h;
      }
      free.x += colW;
      free.w -= colW;
    } else {
      // Lay the row out along the top edge.
      const rowH = free.w > 0 ? rowArea / free.w : 0;
      let x = free.x;
      for (const entry of row) {
        const w = rowH > 0 ? entry.area / rowH : 0;
        out.push({ item: entry.item, x, y: free.y, w, h: rowH });
        x += w;
      }
      free.y += rowH;
      free.h -= rowH;
    }
  };

  let row: Weighted<T>[] = [];
  let index = 0;
  while (index < queue.length) {
    const side = Math.min(free.w, free.h);
    const candidate = [...row, queue[index]];
    if (row.length === 0 || worstAspect(candidate, side) <= worstAspect(row, side)) {
      row = candidate;
      index++;
    } else {
      placeRow(row);
      row = [];
    }
  }
  if (row.length > 0) placeRow(row);
  return out;
}
