import { readFileSync } from "node:fs";
import { spawnSync } from "node:child_process";

const { builds } = JSON.parse(readFileSync(process.argv[2], "utf8"));
for (const build of builds) {
  const run = (args, stdio = "inherit") => spawnSync("docker", ["--context", "desktop-linux", ...args], {stdio});
  // Fingerprinted images are immutable. Explicit LOCAL_TAG is also an immutable
  // identifier: use a new tag for a new build, or an old one to roll back.
  if (run(["image", "inspect", build.image], "ignore").status === 0) {
    console.log(`Reusing ${build.image}`);
    continue;
  }
  const args = build.name === "dispatcher" ? ["-f", "dispatcher/Dockerfile"] : [
    "-f", "blume-runtime/Dockerfile", "--build-arg", `DOCS_INSTANCE=${build.name}`,
    "--build-arg", `DOCS_TITLE=${build.title}`, "--build-arg", `DOCS_DESCRIPTION=${build.description}`,
    "--build-arg", `SITE_URL=${build.site}`,
  ];
  const result = run(["build", "--provenance=false", ...args, "-t", build.image, build.name === "dispatcher" ? "dispatcher" : "."]);
  if (result.status !== 0) process.exit(result.status || 1);
}
