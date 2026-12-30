// Read-only Backstage Catalog API fixture for the local demo.
import { readFileSync } from "node:fs";
import { createServer } from "node:http";

const catalog = readFileSync(new URL("./catalog.json", import.meta.url));
JSON.parse(catalog); // Fail at startup if the fixture is invalid.
const server = createServer((request, response) => {
  const pathname = new URL(request.url, "http://localhost").pathname;
  if (request.method !== "GET") {
    response.writeHead(405, { Allow: "GET" }).end();
  } else if (pathname === "/api/catalog/entities") {
    response.writeHead(200, { "Content-Type": "application/json" }).end(catalog);
  } else if (pathname === "/healthz") {
    response.writeHead(200, { "Content-Type": "application/json" }).end('{"status":"ok"}');
  } else {
    response.writeHead(404).end();
  }
});
server.listen(8080, "0.0.0.0");
process.on("SIGTERM", () => server.close());
