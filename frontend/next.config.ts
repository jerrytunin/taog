import type { NextConfig } from "next";

const internalApiUrl = (
  process.env.TAOG_INTERNAL_API_URL || "http://127.0.0.1:8115"
).replace(/\/+$/, "");

const nextConfig: NextConfig = {
  output: "standalone",
  async rewrites() {
    return [
      {
        source: "/api/:path*",
        destination: `${internalApiUrl}/api/:path*`,
      },
      {
        source: "/mcp",
        destination: `${internalApiUrl}/mcp`,
      },
    ];
  },
};

export default nextConfig;
