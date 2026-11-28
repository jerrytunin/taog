import type { NextConfig } from "next";

// Fully static export for GitHub Pages and Apache (WHM/cPanel) hosting.
const nextConfig: NextConfig = {
  output: "export",
  images: { unoptimized: true },
  trailingSlash: true,
  reactStrictMode: true,
  // ESLint is intentionally not a dependency of the marketing site.
  eslint: { ignoreDuringBuilds: true },
};

export default nextConfig;
