import { defineConfig } from "blume";

const instance = process.env.DOCS_INSTANCE;
const site = process.env.SITE_URL;

if (!instance || !site) {
  throw new Error("DOCS_INSTANCE and SITE_URL are required");
}

if (!/^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$/.test(instance)) {
  throw new Error("DOCS_INSTANCE must be a valid DNS label");
}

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
