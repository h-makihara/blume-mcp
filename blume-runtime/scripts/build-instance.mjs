import { spawn } from "node:child_process";
import { createRequire } from "node:module";
import { realpathSync, statSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dnsLabel = /^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$/;

export function resolveBuildInput(environment, repoRoot) {
  const instance = environment.DOCS_INSTANCE;
  const siteUrl = environment.SITE_URL;
  if (!instance || !siteUrl) {
    throw new Error("DOCS_INSTANCE and SITE_URL are required");
  }
  if (!dnsLabel.test(instance)) {
    throw new Error("DOCS_INSTANCE must be a valid DNS label");
  }

  const url = new URL(siteUrl);
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error("SITE_URL must use http or https");
  }

  const docsRoot = realpathSync(path.join(repoRoot, "docs"));
  const candidate = path.join(docsRoot, instance);
  let docsDir;
  try {
    docsDir = realpathSync(candidate);
  } catch {
    throw new Error(`docs instance does not exist: docs/${instance}`);
  }
  if (
    !docsDir.startsWith(`${docsRoot}${path.sep}`) ||
    !statSync(docsDir).isDirectory()
  ) {
    throw new Error(`docs instance escapes docs root: docs/${instance}`);
  }

  return { docsDir, instance, siteUrl: url.toString().replace(/\/$/, "") };
}

async function main() {
  const scriptDir = path.dirname(fileURLToPath(import.meta.url));
  const runtimeDir = path.resolve(scriptDir, "..");
  const repoRoot = path.resolve(runtimeDir, "..");
  resolveBuildInput(process.env, repoRoot);

  const require = createRequire(import.meta.url);
  const blumePackage = require.resolve("blume/package.json");
  const blumeCli = path.join(path.dirname(blumePackage), "bin", "blume.mjs");
  const child = spawn(process.execPath, [blumeCli, "build"], {
    cwd: runtimeDir,
    env: process.env,
    stdio: "inherit",
  });
  child.on("error", (error) => {
    console.error(error.message);
    process.exitCode = 1;
  });
  child.on("exit", (code) => {
    process.exitCode = code ?? 1;
  });
}

if (fileURLToPath(import.meta.url) === path.resolve(process.argv[1] ?? "")) {
  await main();
}
