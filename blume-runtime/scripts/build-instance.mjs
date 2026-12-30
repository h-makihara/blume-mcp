import { spawn } from "node:child_process";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { resolveBuildInput } from "./build-input.mjs";
export { resolveBuildInput } from "./build-input.mjs";

async function main() {
  const scriptDir = path.dirname(fileURLToPath(import.meta.url));
  const runtimeDir = path.resolve(scriptDir, "..");
  const repoRoot = path.resolve(runtimeDir, "..");
  const input = resolveBuildInput(process.env, repoRoot);

  const require = createRequire(import.meta.url);
  const blumePackage = require.resolve("blume/package.json");
  const blumeCli = path.join(path.dirname(blumePackage), "bin", "blume.mjs");
  const child = spawn(process.execPath, [blumeCli, "build"], {
    cwd: runtimeDir,
    env: {...process.env, SITE_URL: input.siteUrl},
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
