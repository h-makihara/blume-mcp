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

// MCP Streamable HTTP headers
const MCP_HEADERS = {
  "Content-Type": "application/json",
  "Accept": "application/json, text/event-stream",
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

  // MCP JSON-RPC contract validation
  const mcpUrl = `${baseUrl}/mcp`;

  // 1. Validate POST /mcp is not 404 (basic route check)
  const mcpGet = await fetch(mcpUrl);
  assert.notEqual(mcpGet.status, 404);

  // 2. Validate MCP initialize
  const initRes = await fetch(mcpUrl, {
    method: "POST",
    headers: MCP_HEADERS,
    body: JSON.stringify({
      jsonrpc: "2.0",
      id: 1,
      method: "initialize",
      params: {
        protocolVersion: "2025-06-18",
        capabilities: {},
        clientInfo: { name: "test-client", version: "1.0.0" },
      },
    }),
  });
  const initText = await initRes.text();
  assert.equal(initRes.status, 200, `initialize response status: ${initRes.status}, body: ${initText}`);
  const initBody = JSON.parse(initText);
  assert.equal(initBody.jsonrpc, "2.0");
  assert.equal(initBody.id, 1);
  assert.ok(initBody.result, "initialize should return a result");
  assert.ok(initBody.result.serverInfo, "initialize should return serverInfo");
  assert.ok(initBody.result.capabilities, "initialize should return capabilities");

  // 3. Validate MCP tools/list returns the expected 4 read-only tools
  const toolsRes = await fetch(mcpUrl, {
    method: "POST",
    headers: MCP_HEADERS,
    body: JSON.stringify({
      jsonrpc: "2.0",
      id: 2,
      method: "tools/list",
      params: {},
    }),
  });
  const toolsText = await toolsRes.text();
  assert.equal(toolsRes.status, 200, `tools/list response status: ${toolsRes.status}, body: ${toolsText}`);
  const toolsBody = JSON.parse(toolsText);
  assert.equal(toolsBody.jsonrpc, "2.0");
  assert.equal(toolsBody.id, 2);
  assert.ok(Array.isArray(toolsBody.result.tools), "tools/list should return an array of tools");

  const toolNames = toolsBody.result.tools.map((t) => t.name).sort();
  const expectedTools = ["get_navigation", "get_page", "list_pages", "search_docs"];
  assert.deepEqual(toolNames, expectedTools);

  const downstream = spawnSync("go", ["test", "-count=1", "-run", "^TestClientWithBlumeRuntime$", "./internal/mcpclient"], {
    cwd: path.resolve(runtimeDir, "../dispatcher"), encoding: "utf8", timeout: 60000,
    env: {...process.env, BLUME_MCP_RUNTIME_URL: baseUrl},
  });
  assert.equal(downstream.status, 0, `Dispatcher -> Blume MCP: ${downstream.stdout}\n${downstream.stderr}`);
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
