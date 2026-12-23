// Starts VS Code with the packaged extension on the fixture and runs
// shots.cjs inside it, which saves screenshots to SHOTS.
import { cpSync, mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { runTests } from "@vscode/test-electron";

const here = dirname(fileURLToPath(import.meta.url));
const workspace = mkdtempSync(join(tmpdir(), "vex-shots-"));
cpSync(join(here, "..", "integration", "fixture"), workspace, { recursive: true });
mkdirSync(join(workspace, ".vscode"));
writeFileSync(join(workspace, ".vscode", "settings.json"), JSON.stringify({ "vex.path": resolve(process.env.VEX) }));
const userData = join(here, "..", "..", ".vscode-test", "shots-user");
mkdirSync(join(userData, "User"), { recursive: true });
writeFileSync(join(userData, "User", "settings.json"), JSON.stringify({
  "workbench.colorTheme": "Default Dark Modern",
  "window.newWindowDimensions": "maximized",
  "editor.minimap.enabled": false,
  "workbench.startupEditor": "none",
  "editor.fontSize": 15,
  "workbench.tips.enabled": false,
  "chat.commandCenter.enabled": false,
  "workbench.secondarySideBar.defaultVisibility": "hidden",
}));
await runTests({
  version: process.env.VSCODE_VERSION,
  extensionDevelopmentPath: resolve(process.env.VEX_EXTENSION),
  extensionTestsPath: join(here, "shots.cjs"),
  launchArgs: [workspace, "--disable-extensions", "--disable-workspace-trust", "--user-data-dir", userData],
  extensionTestsEnv: { ...process.env },
});
