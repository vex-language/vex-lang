// Starts VS Code with the extension and the fixture project, and runs suite.cjs inside it.
// VSCODE_PATH names an installed VS Code to use instead of downloading one,
// VSCODE_VERSION the version to download, VEX the vex executable to test with
// instead of the one on the PATH, and VEX_EXTENSION the folder of the
// extension to load, such as a packaged .vsix unpacked, instead of this one.
import { cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { runTests } from "@vscode/test-electron";

const here = dirname(fileURLToPath(import.meta.url));
const workspace = mkdtempSync(join(tmpdir(), "vex-vscode-"));
cpSync(join(here, "fixture"), workspace, { recursive: true });

// The editor takes its PATH from the login shell, so the vex to test with is
// named in the workspace's settings as well.
const env = { ...process.env };
if (process.env.VEX) {
  const vex = resolve(process.env.VEX);
  env.PATH = dirname(vex) + delimiter + env.PATH;
  mkdirSync(join(workspace, ".vscode"));
  writeFileSync(join(workspace, ".vscode", "settings.json"), JSON.stringify({ "vex.path": vex }));
}

try {
  await runTests({
    vscodeExecutablePath: process.env.VSCODE_PATH,
    version: process.env.VSCODE_VERSION,
    extensionDevelopmentPath: process.env.VEX_EXTENSION ? resolve(process.env.VEX_EXTENSION) : resolve(here, "..", ".."),
    extensionTestsPath: join(here, "suite.cjs"),
    launchArgs: [workspace, "--disable-extensions", "--disable-workspace-trust"],
    extensionTestsEnv: env,
  });
} finally {
  rmSync(workspace, { recursive: true, force: true });
}
