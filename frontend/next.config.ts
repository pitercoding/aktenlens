import type { NextConfig } from "next";
import { securityHeaders } from "./src/lib/security-headers";

// backendUrl is where /api/* goes. It is read when the app is built.
function backendUrl(): string {
  const url = process.env.BACKEND_URL;

  // Fail the build instead of publishing a site that calls localhost.
  if (!url && process.env.VERCEL_ENV === "production") {
    throw new Error("BACKEND_URL is required in production");
  }

  return (url ?? "http://localhost:8080").replace(/\/+$/, "");
}

const nextConfig: NextConfig = {
  // Only the Docker image asks for the self-contained server.
  output: process.env.NEXT_OUTPUT === "standalone" ? "standalone" : undefined,

  // The browser only talks to this site; Next.js forwards the API calls. That
  // keeps the SameSite=Lax session cookie working, with no CORS.
  async rewrites() {
    return [{ source: "/api/:path*", destination: `${backendUrl()}/api/:path*` }];
  },

  // Does not tell visitors which framework answers.
  poweredByHeader: false,

  async headers() {
    const isDev = process.env.NODE_ENV === "development";

    return [{ source: "/:path*", headers: securityHeaders(isDev) }];
  },

  // Both stop "next dev" from writing AGENTS.md (notes for AI assistants).
  agentRules: false,
  experimental: {
    agentUpgrade: false,
    // A question may take up to 50 s in the API; the default here is 30 s.
    proxyTimeout: 60_000,
  },

  // Tailwind 4 runs as a Turbopack loader.
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
};

export default nextConfig;
