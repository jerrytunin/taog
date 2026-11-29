/** Returns a safe #rrggbb color for user-supplied tag colors, falling back to the muted palette tone. */
export function tagColor(color: string | null | undefined): string {
  return color && /^#[0-9a-f]{6}$/i.test(color) ? color : "#8b948f";
}

/** Mirrors the backend guard: "keep-forever" or "#keep-forever", any case. */
export function isKeepForever(name: string): boolean {
  return name.trim().replace(/^#/, "").toLowerCase() === "keep-forever";
}
