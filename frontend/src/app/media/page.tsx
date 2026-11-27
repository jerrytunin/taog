export default function MediaPage() {
  return (
    <div className="space-y-6">
      <section className="border border-[#242927] bg-[#131615] rounded-md p-5">
        <p className="font-mono text-[11px] uppercase tracking-widest text-[#f59e0b]">
          Tab 04 // Perceptual Media Studio
        </p>
        <h1 className="text-xl font-semibold tracking-tight mt-1">
          Perceptual Image, Video & Audio Similarity + Filmstrip Previews
        </h1>
        <p className="text-sm text-[#8b948f] mt-2">
          Detects resized, cropped, or re-encoded media across mounts using 64-bit{" "}
          <span className="font-mono text-[#f3f2ed]">dHash / pHash</span> (Hamming distance &le; 8) and{" "}
          <span className="font-mono text-[#f3f2ed]">ffmpeg</span> 4-frame hover filmstrips.
        </p>
      </section>

      <section className="border border-dashed border-[#242927] bg-[#131615]/50 rounded-md p-8 text-center space-y-2">
        <p className="font-mono text-xs uppercase tracking-widest text-[#8b948f]">
          No Perceptual Media Clusters Indexed Yet (Task T5)
        </p>
        <p className="text-sm text-[#8b948f] max-w-xl mx-auto">
          WebP thumbnails and 4-frame video sprite sheets are written to{" "}
          <span className="font-mono text-[#f3f2ed]">TAOG_THUMB_DIR</span> during media scans.
        </p>
      </section>
    </div>
  );
}
