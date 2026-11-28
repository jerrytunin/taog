import type { Metadata, Viewport } from "next";
import { Geist, Geist_Mono } from "next/font/google";
import { SITE_DESCRIPTION, SITE_URL } from "@/lib/site";
import "./globals.css";

const geistSans = Geist({
  subsets: ["latin"],
  variable: "--font-geist-sans",
  display: "swap",
});

const geistMono = Geist_Mono({
  subsets: ["latin"],
  variable: "--font-geist-mono",
  display: "swap",
});

export const metadata: Metadata = {
  metadataBase: new URL(SITE_URL),
  title: {
    default: "Taog — Self-hosted storage intelligence",
    template: "%s · Taog",
  },
  description: SITE_DESCRIPTION,
  applicationName: "Taog",
  keywords: [
    "self-hosted",
    "homelab",
    "NAS",
    "deduplication",
    "BLAKE3",
    "bit-rot",
    "SQLite FTS5",
    "OCR search",
    "storage analytics",
    "MCP",
  ],
  icons: { icon: "/taog.svg" },
  alternates: { canonical: "/" },
  openGraph: {
    type: "website",
    url: SITE_URL,
    siteName: "Taog",
    title: "Taog — Self-hosted storage intelligence",
    description: SITE_DESCRIPTION,
  },
  twitter: {
    card: "summary",
    title: "Taog — Self-hosted storage intelligence",
    description: SITE_DESCRIPTION,
  },
};

export const viewport: Viewport = {
  themeColor: "#0b0d0c",
  colorScheme: "dark",
};

export default function RootLayout({
  children,
}: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en" className={`${geistSans.variable} ${geistMono.variable}`}>
      <body className="bg-ink text-bone antialiased">
        <a
          href="#main"
          className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-3 focus:z-50 focus:rounded focus:bg-signal focus:px-3 focus:py-2 focus:font-mono focus:text-xs focus:text-ink"
        >
          Skip to content
        </a>
        {children}
      </body>
    </html>
  );
}
