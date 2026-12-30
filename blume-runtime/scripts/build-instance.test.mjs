import assert from "node:assert/strict";
import { mkdir, mkdtemp, realpath, rm, writeFile, symlink, rename } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { resolveBuildInput } from "./build-instance.mjs";

const validEnvironment = {
  DOCS_INSTANCE: "agent",
  SITE_URL: "https://agent.int.mcp.example.com",
};

test("resolveBuildInput rejects missing required environment variables", async (t) => {
  const repoRoot = await createRepository(t);

  assert.throws(
    () => resolveBuildInput({}, repoRoot),
    /DOCS_INSTANCE and SITE_URL are required/,
  );
  assert.throws(
    () => resolveBuildInput({ DOCS_INSTANCE: "agent" }, repoRoot),
    /DOCS_INSTANCE and SITE_URL are required/,
  );
});

test("resolveBuildInput rejects path traversal", async (t) => {
  const repoRoot = await createRepository(t);

  for (const instance of ["../server", "agent/../server", "/tmp/server"]) {
    assert.throws(
      () =>
        resolveBuildInput(
          { ...validEnvironment, DOCS_INSTANCE: instance },
          repoRoot,
        ),
      /valid DNS label/,
    );
  }
});

test("resolveBuildInput rejects a missing docs instance", async (t) => {
  const repoRoot = await createRepository(t);

  assert.throws(
    () =>
      resolveBuildInput(
        { ...validEnvironment, DOCS_INSTANCE: "missing" },
        repoRoot,
      ),
    /docs instance does not exist/,
  );
});

test("resolveBuildInput resolves an existing docs instance", async (t) => {
  const repoRoot = await createRepository(t);

  assert.deepEqual(resolveBuildInput(validEnvironment, repoRoot), {
    docsDir: await realpath(path.join(repoRoot, "docs", "agent")),
    instance: "agent",
    siteUrl: "https://agent.int.mcp.example.com",
  });
});

async function createRepository(t) {
  const repoRoot = await mkdtemp(path.join(os.tmpdir(), "blume-runtime-test-"));
  t.after(async () => {
    await rm(repoRoot, { recursive: true, force: true });
  });

  const docsDir = path.join(repoRoot, "docs", "agent");
  await mkdir(docsDir, { recursive: true });
  await writeFile(path.join(docsDir, "index.md"), "# Agent\n");
  return repoRoot;
}

test("rejects credentials and ambiguous site parameters", async (t) => {
 const root = await createRepository(t);
 for (const SITE_URL of ["https://u:p@example.com", "https://example.com?", "https://example.com#"]) {
  assert.throws(() => resolveBuildInput({...validEnvironment,SITE_URL}, root), /credentials/);
 }
});
test("rejects symlinked documentation", async (t) => {
 const root = await createRepository(t);
 await symlink("index.md",path.join(root,"docs","agent","linked.md"));
 assert.throws(() => resolveBuildInput(validEnvironment,root), /ordinary files/);
});

test("rejects a redirected docs root", async (t) => {
 const root=await createRepository(t);
 await rename(path.join(root,"docs"),path.join(root,"outside"));
 await symlink("outside",path.join(root,"docs"));
 assert.throws(()=>resolveBuildInput(validEnvironment,root),/docs root/);
});
