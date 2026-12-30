import { realpathSync, statSync, lstatSync, readdirSync } from "node:fs";
import path from "node:path";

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

  if (["index","dispatcher","sample-catalog"].includes(instance)) throw new Error("DOCS_INSTANCE is reserved");
  const url = new URL(siteUrl);
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error("SITE_URL must use http or https");
  }

  if (url.username || url.password || siteUrl.includes("?") || siteUrl.includes("#")) throw new Error("SITE_URL cannot contain credentials, a query, or a fragment");

  const docsPath = path.join(realpathSync(repoRoot), "docs");
  if (!lstatSync(docsPath).isDirectory() || lstatSync(docsPath).isSymbolicLink()) throw new Error("docs root must be an ordinary directory");
  const docsRoot = realpathSync(docsPath);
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

  if (lstatSync(candidate).isSymbolicLink()) throw new Error("docs instance cannot be a symlink");
  const checkTree = (dir) => {
    for (const name of readdirSync(dir)) {
      const entry = path.join(dir,name); const stat=lstatSync(entry);
      if (stat.isSymbolicLink() || (!stat.isDirectory() && !stat.isFile())) throw new Error("docs input must contain ordinary files and directories");
      if (stat.isDirectory()) checkTree(entry);
    }
  };
  checkTree(docsDir);
  return { docsDir, instance, siteUrl: url.toString().replace(/\/$/, "") };
}
