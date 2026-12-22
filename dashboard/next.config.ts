import type { NextConfig } from "next";

const config: NextConfig = {
  output: "standalone",
  // next dev would otherwise write AGENTS.md into the project on every start.
  agentRules: false,
  experimental: { agentUpgrade: false },
};

export default config;
