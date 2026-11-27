import type { Metadata } from "next";
import { AppShell } from "@/components/AppShell";
import "./globals.css";

export const metadata: Metadata = {
  title: "Taog — Unified Storage Intelligence",
  description:
    "Self-hosted multi-host search, BLAKE3 & Merkle deduplication, perceptual media studio, and bit-rot self-healing.",
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html lang="en">
      <body className="antialiased selection:bg-[#f59e0b]/30 selection:text-[#f3f2ed]">
        <AppShell>{children}</AppShell>
      </body>
    </html>
  );
}
