import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import https from "node:https";

// Trust only the certificate from this local release; preserve hostname checks.
const ca = readFileSync(process.argv[2]);
async function request(host, path, body) {
  return new Promise((resolve, reject) => {
    const payload = body ? JSON.stringify(body) : undefined;
    const req = https.request({
      hostname: `${host}.int.blume.localhost`,
      port: 443, path, ca,
      lookup: (_name, options, callback) => {
        if (options.all) callback(null, [{ address: "127.0.0.1", family: 4 }]);
        else callback(null, "127.0.0.1", 4);
      },
      method: payload ? "POST" : "GET",
      headers: {
        Accept: "application/json, text/event-stream",
        ...(payload ? { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(payload) } : {}),
      },
    }, (res) => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", (chunk) => { text += chunk; });
      res.on("end", () => {
        if (res.statusCode !== 200) reject(new Error(`${host}${path}: HTTP ${res.statusCode}: ${text}`));
        else resolve(text);
      });
      res.on("error", reject);
    });
    req.setTimeout(10000, () => req.destroy(new Error("Request timed out")));
    req.on("error", reject);
    req.end(payload);
  });
}
async function rpc(host, method, params) {
  const result = JSON.parse(await request(host, "/mcp", {jsonrpc: "2.0", id: 1, method, params}));
  assert.ok(!result.error, JSON.stringify(result.error));
  return result.result;
}

await request("dispatcher", "/healthz");
await request("dispatcher", "/readyz");
let snapshot;
for (let attempt = 0; attempt < 20; attempt++) {
  snapshot = JSON.parse(await request("dispatcher", "/v1/instances"));
  if (snapshot.ready && !snapshot.stale) break;
  await new Promise((resolve) => setTimeout(resolve, 1000));
}
assert.equal(snapshot.ready, true, JSON.stringify(snapshot));
assert.equal(snapshot.stale, false, JSON.stringify(snapshot));
const initParams = {protocolVersion: "2025-06-18", capabilities: {}, clientInfo: {name: "blume-local-smoke", version: "1.0.0"}};
const dispatcherInit = await rpc("dispatcher", "initialize", initParams);
assert.equal(dispatcherInit.serverInfo.name, "blume-dispatcher");
const dispatcherTools = await rpc("dispatcher", "tools/list", {});
assert.deepEqual(dispatcherTools.tools.map((tool) => tool.name).sort(), ["get_page", "list_mcp_servers", "route_query", "search"]);
const listed = await rpc("dispatcher", "tools/call", {name: "list_mcp_servers", arguments: {}});
assert.deepEqual(JSON.parse(listed.content[0].text).instances, snapshot.instances);

for (const instance of snapshot.instances) {
  const hostname = new URL(instance.mcpUrl).hostname;
  assert.match(hostname, /^[a-z0-9-]+\.int\.blume\.localhost$/);
  const host = hostname.split(".")[0];
  assert.match(await request(host, "/healthz"), /ok/);
  assert.ok((await request(host, "/llms.txt")).length > 0);
  assert.ok((await request(host, "/llms-full.txt")).length > 0);
  const discovery = JSON.parse(await request(host, "/.well-known/mcp.json"));
  assert.equal(discovery.servers[0].url, instance.mcpUrl);
  assert.ok((await rpc(host, "initialize", initParams)).serverInfo);
  const {tools} = await rpc(host, "tools/list", {});
  assert.deepEqual(tools.map((tool) => tool.name).sort(), ["get_navigation", "get_page", "list_pages", "search_docs"]);
  const listing = await rpc(host, "tools/call", {name: "list_pages", arguments: {}});
  assert.ok(!listing.isError, JSON.stringify(listing));
  const pages = JSON.parse(listing.content[0].text);
  assert.ok(pages.length > 0, `${host} has no pages`);
  const route = pages[0].route;
  const direct = await rpc(host, "tools/call", {name: "get_page", arguments: {route}});
  assert.ok(!direct.isError, JSON.stringify(direct));
  const forwarded = await rpc("dispatcher", "tools/call", {name: "get_page", arguments: {server: instance.name, path: route}});
  assert.ok(!forwarded.isError, JSON.stringify(forwarded));
  assert.deepEqual(JSON.parse(forwarded.content[0].text).content, direct.content);
  console.log(`PASS ${host}: documents, discovery, direct and aggregated MCP page retrieval`);
}

// Keep stronger search expectations for the bundled examples when present.
for (const [host, query, expectedRoute] of [["agent", "Agentの認証設定", "/authentication"], ["server", "Serverのデプロイ", "/deployment"]]) {
  const instance = snapshot.instances.find((item) => item.name === `blume-mcp-${host}`);
  if (!instance) continue;
  const routed = JSON.parse(await request("dispatcher", "/v1/route", {query, topK: 1}));
  assert.equal(routed.candidates[0]?.name, instance.name, JSON.stringify(routed));
  const searched = await rpc("dispatcher", "tools/call", {name: "search", arguments: {query}});
  assert.ok(!searched.isError, JSON.stringify(searched));
  const hits = JSON.parse(searched.content[0].text).results;
  assert.ok(hits.some((hit) => hit.server === instance.name && hit.route === expectedRoute), JSON.stringify(hits));
  console.log(`PASS dispatcher search: ${query} -> ${instance.name}`);
}
