import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, writeFileSync, rmSync, renameSync, symlinkSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { planBuilds } from "./plan.mjs";

function fixture(t) {
  const root = mkdtempSync(path.join(os.tmpdir(), "blume-plan-"));
  t.after(() => rmSync(root, {recursive: true, force: true}));
  for (const dir of ["blume-runtime", "dispatcher", "docs/agent", "docs/server"]) mkdirSync(path.join(root, dir), {recursive: true});
  for (const file of ["package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", "blume-runtime/Dockerfile", "dispatcher/main.go", "docs/agent/index.md", "docs/server/index.md"]) writeFileSync(path.join(root, file), file);
  const instances = ["agent", "server"].map((Name) => ({Name, Title: Name, Description: `${Name} docs`, Replicas: {int: 1}, Resources: {Requests: {CPU: "100m", Memory: "128Mi"}, Limits: {CPU: "500m", Memory: "512Mi"}}}));
  return {root, instances};
}

test("document updates only change that instance's image; shared runtime changes all Blumes", (t) => {
  const {root, instances} = fixture(t);
  const before = planBuilds(root, instances);
  writeFileSync(path.join(root, "docs/agent/index.md"), "updated agent");
  const after = planBuilds(root, instances);
  assert.notEqual(after.builds[0].image, before.builds[0].image);
  assert.equal(after.builds[1].image, before.builds[1].image);
  assert.equal(after.values.dispatcher.image, before.values.dispatcher.image);
  writeFileSync(path.join(root, "blume-runtime/Dockerfile"), "new runtime");
  const shared = planBuilds(root, instances);
  assert.notEqual(shared.builds[0].image, after.builds[0].image);
  assert.notEqual(shared.builds[1].image, after.builds[1].image);
  assert.equal(shared.values.dispatcher.image, after.values.dispatcher.image);
});

test("targeted update and rollback preserve deployed neighbours", (t) => {
  const {root, instances} = fixture(t);
  const initial = planBuilds(root, instances, {}, {tag: "old"});
  for (const tag of ["new", "old"]) {
    const next = planBuilds(root, instances, initial.values, {instance: "agent", tag});
    assert.equal(next.builds.length, 1);
    assert.equal(next.values.documentation.instances[0].image, `blume-mcp-local/agent:${tag}`);
    assert.deepEqual(next.values.documentation.instances[1], initial.values.documentation.instances[1]);
    assert.deepEqual(next.values.dispatcher, initial.values.dispatcher);
  }
  assert.throws(() => planBuilds(root, instances, {}, {instance: "agent"}), /No deployed image/);
  assert.throws(() => planBuilds(root, instances, {}, {instance: "typo"}), /Unknown instance/);
});

test("targeted build uses only selected input and previous image pins", (t) => {
 const {root,instances}=fixture(t);
 const old=planBuilds(root,instances);
 rmSync(path.join(root,"docs/server"), {recursive:true});
 rmSync(path.join(root,"dispatcher"), {recursive:true});
 const next=planBuilds(root,instances,old.values,{instance:"agent"});
 assert.equal(next.builds.length,1);
 assert.equal(next.values.documentation.instances[1].image,old.values.documentation.instances[1].image);
 assert.equal(next.values.dispatcher.image,old.values.dispatcher.image);
});

test("rejects a symlinked docs root", (t) => {
 const {root,instances}=fixture(t);
 renameSync(path.join(root,"docs"),path.join(root,"outside"));
 symlinkSync("outside",path.join(root,"docs"));
 assert.throws(()=>planBuilds(root,instances),/docs root/);
});
