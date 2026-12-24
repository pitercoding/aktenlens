import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // Both stop "next dev" from writing AGENTS.md (notes for AI assistants).
  agentRules: false,
  experimental: { agentUpgrade: false },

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
