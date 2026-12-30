import { defineConfig } from "blume";

import path from "node:path";
import { resolveBuildInput } from "./scripts/build-input.mjs";

const { instance, siteUrl: site } = resolveBuildInput(process.env, path.resolve(process.cwd(), ".."));

export default defineConfig({
  title: process.env.DOCS_TITLE ?? instance,
  description: process.env.DOCS_DESCRIPTION,
  content: {
    sources: [{ type: "filesystem", root: `../docs/${instance}` }],
  },
  deployment: {
    output: "server",
    adapter: "node",
    site,
  },
  ai: {
    llmsTxt: { enabled: true },
    mcp: {
      enabled: true,
      route: "/mcp",
      name: instance,
    },
  },
});
