import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import net from "node:net";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const runtimeDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const buildEnvironment = {
  ...process.env,
  DOCS_DESCRIPTION: "Agent runtime integration test",
  DOCS_INSTANCE: "agent",
  DOCS_TITLE: "Agent MCP Documentation",
  SITE_URL: "https://agent.int.mcp.example.com",
};

test("built server exposes the Task 2 HTTP contract", async (t) => {
  const build = spawnSync(process.execPath, ["scripts/build-instance.mjs"], {
    cwd: runtimeDir,
    encoding: "utf8",
    env: buildEnvironment,
  });
  assert.equal(build.status, 0, `${build.stdout}\n${build.stderr}`);

  const port = await getAvailablePort();
  const server = spawn(process.execPath, ["dist/server/entry.mjs"], {
    cwd: runtimeDir,
    env: {
      ...process.env,
      HOST: "127.0.0.1",
      NODE_ENV: "production",
      PORT: String(port),
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let logs = "";
  server.stdout.on("data", (chunk) => {
    logs += chunk;
  });
  server.stderr.on("data", (chunk) => {
    logs += chunk;
  });
  t.after(() => server.kill("SIGTERM"));

  const baseUrl = `http://127.0.0.1:${port}`;
  await waitForServer(baseUrl, server, () => logs);

  const health = await fetch(`${baseUrl}/healthz`);
  assert.equal(health.status, 200);
  assert.match(await health.text(), /ok/);

  const llms = await fetch(`${baseUrl}/llms.txt`);
  assert.equal(llms.status, 200);
  assert.match(await llms.text(), /# Agent MCP Documentation/);

  const llmsFull = await fetch(`${baseUrl}/llms-full.txt`);
  assert.equal(llmsFull.status, 200);
  assert.match(await llmsFull.text(), /Agent MCP instance documentation/);

  const discovery = await fetch(`${baseUrl}/.well-known/mcp.json`);
  assert.equal(discovery.status, 200);
  assert.deepEqual(await discovery.json(), {
    servers: [
      {
        name: "agent",
        transport: "streamable-http",
        url: "https://agent.int.mcp.example.com/mcp",
      },
    ],
  });

  const mcp = await fetch(`${baseUrl}/mcp`);
  assert.notEqual(mcp.status, 404);
});

async function getAvailablePort() {
  const server = net.createServer();
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  const { port } = server.address();
  await new Promise((resolve) => server.close(resolve));
  return port;
}

async function waitForServer(baseUrl, server, readLogs) {
  for (let attempt = 0; attempt < 100; attempt += 1) {
    if (server.exitCode !== null) {
      throw new Error(`server exited with ${server.exitCode}:\n${readLogs()}`);
    }
    try {
      const response = await fetch(`${baseUrl}/healthz`);
      if (response.ok) return;
    } catch {
      // The server has not bound its socket yet.
    }
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  throw new Error(`server did not become ready:\n${readLogs()}`);
}
