import { createHash } from "node:crypto";
import { lstatSync, readFileSync, readdirSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const ignored = new Set(["node_modules", "dist", ".blume", ".DS_Store", ".git"]);
function hashTree(hash, root, relative) {
  const filename = path.join(root, relative);
  const stat = lstatSync(filename);
  if (stat.isSymbolicLink()) throw new Error(`Build input cannot be a symlink: ${relative}`);
  if (stat.isDirectory()) {
    for (const name of readdirSync(filename).sort()) {
      if (!ignored.has(name)) hashTree(hash, root, path.join(relative, name));
    }
  } else if (stat.isFile()) {
    const bytes = readFileSync(filename);
    hash.update(`${relative}\0${bytes.length}\0`).update(bytes);
  } else { throw new Error(`Unsupported build input: ${relative}`); }
}
function fingerprint(root, paths, metadata = {}) {
  const hash = createHash("sha256").update(JSON.stringify(metadata));
  for (const relative of paths) hashTree(hash, root, relative);
  return `sha-${hash.digest("hex")}`;
}

export function planBuilds(root, instances, previous = {}, { instance = "", tag = "" } = {}) {
  if (tag && (!/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/.test(tag) || tag === "latest")) throw new Error("LOCAL_TAG must be a fixed Docker tag");
  if (instance && instance !== "dispatcher" && !instances.some((item) => item.Name === instance)) throw new Error(`Unknown instance: ${instance}`);
  const builds = [];
  const descriptions = {};
  const pin = (name, createBuild) => {
    if (!instance || instance === name) {
      const build = createBuild();
      builds.push(build);
      return build.image;
    }
    const image = name === "dispatcher" ? previous.dispatcher?.image : previous.documentation?.instances?.find((item) => item.name === name)?.image;
    if (!image) throw new Error(`No deployed image for ${name}; run a full deploy-local first`);
    return image;
  };
  const documentation = instances.map((item) => {
    const name = item.Name;
    if (name === "dispatcher" || name === "sample-catalog" || name === "index") throw new Error(`Reserved local instance name: ${name}`);
    const site = `https://${name}.int.blume.localhost`;
    const build = () => {
      const docsRoot = lstatSync(path.join(root,"docs"));
      if (!docsRoot.isDirectory() || docsRoot.isSymbolicLink()) throw new Error("docs root must be an ordinary directory");
      const imageTag = tag || fingerprint(root, ["package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", "blume-runtime", `docs/${name}`], {site, title: item.Title, description: item.Description});
      return {name, image: `blume-mcp-local/${name}:${imageTag}`, title: item.Title, description: item.Description, site};
    };
    descriptions[name] = item.Description;
    return {
      name, title: item.Title, image: pin(name, build), host: `${name}.int.blume.localhost`, replicas: item.Replicas.int,
      mcpPath: "/mcp", llmsPath: "/llms.txt", catalogEntityRef: `component:default/blume-mcp-${name}`,
      resources: {requests: {cpu: item.Resources.Requests.CPU, memory: item.Resources.Requests.Memory}, limits: {cpu: item.Resources.Limits.CPU, memory: item.Resources.Limits.Memory}},
    };
  });
  const dispatcherImage = pin("dispatcher", () => {
    const dispatcherTag = tag || fingerprint(root, ["dispatcher"]);
    return {name: "dispatcher", image: `blume-mcp-local/dispatcher:${dispatcherTag}`};
  });
  return {builds, values: {documentation: {instances: documentation}, dispatcher: {image: dispatcherImage}, catalog: {descriptions}}};
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [input, previous, output] = process.argv.slice(2);
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
  const plan = planBuilds(root, JSON.parse(readFileSync(input, "utf8")), JSON.parse(readFileSync(previous, "utf8")), {instance: process.env.INSTANCE, tag: process.env.LOCAL_TAG});
  writeFileSync(output, JSON.stringify(plan, null, 2));
  writeFileSync(`${output}.values.json`, JSON.stringify(plan.values, null, 2));
}
