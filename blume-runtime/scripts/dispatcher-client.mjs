import assert from "node:assert/strict";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";

const client = new Client({name: "dispatcher-integration", version: "1.0.0"});
try {
  await client.connect(new StreamableHTTPClientTransport(new URL(process.argv[2])));
  const {tools} = await client.listTools();
  assert.deepEqual(tools.map((tool) => tool.name).sort(), ["get_page", "list_mcp_servers", "route_query", "search"]);
  const list = await client.callTool({name: "list_mcp_servers", arguments: {}});
  assert.equal(list.isError, undefined);
  assert.equal(JSON.parse(list.content[0].text).instances.length, 2);
  const search = await client.callTool({name: "search", arguments: {query: "authentication"}});
  const hits = JSON.parse(search.content[0].text).results;
  assert.equal(hits[0].server, "agent");
  const page = await client.callTool({name: "get_page", arguments: {server: hits[0].server, path: hits[0].route}});
  assert.match(page.content[0].text, /Authentication/);
  const route = await client.callTool({name: "route_query", arguments: {query: "agent", topK: 1}});
  assert.equal(JSON.parse(route.content[0].text).candidates[0].name, "agent");
} finally {
  await client.close();
}
