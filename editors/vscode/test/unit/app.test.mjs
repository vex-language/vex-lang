import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { isAppProject } from "../../out/app.js";

test("recognizes app projects", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "vex-app-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const project = (name, toml, folders = []) => {
    const p = join(dir, name);
    mkdirSync(p);
    writeFileSync(join(p, "package.toml"), toml);
    for (const f of folders) mkdirSync(join(p, f));
    return p;
  };
  assert.equal(isAppProject(project("tool", '[package]\nname = "tool"\n')), false);
  assert.equal(isAppProject(project("app", '[package]\nname = "app"\n\n[app]\nid = "org.example.app"\n')), true);
  assert.equal(isAppProject(project("ios", '[package]\nname = "ios"\n', ["ios"])), true);
  assert.equal(isAppProject(project("android", '[package]\nname = "android"\n', ["android"])), true);
  assert.equal(isAppProject(undefined), false);
});
