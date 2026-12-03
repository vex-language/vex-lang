import * as fs from "node:fs";
import * as path from "node:path";
import * as vscode from "vscode";
import { splitArgs } from "./args";
import { runActive, runVexTask } from "./tasks";
import { activeProject, activeVexFile, execVex, runTarget, showMissingVex, vexEnv, vexPath, vexVersion } from "./vex";

/** The systems `vex build --target` builds for. */
export const targets = ["linux-x64", "linux-arm64", "linux-armv7", "macos-arm64", "macos-x64", "windows-x64"];

const docsUrl = "https://vexlang.org/docs";

/** Returns the project to work on, or tells the user to open one. */
function requireProject(uri?: vscode.Uri): string | undefined {
  const project = activeProject(uri);
  if (!project) void vscode.window.showWarningMessage("Vex: open a folder or a .vx file first.");
  return project;
}

/** Returns what to build for [uri] or the active editor: the project, or a lone .vx file. */
async function buildTarget(uri?: vscode.Uri): Promise<string | undefined> {
  if (uri?.fsPath.endsWith(".vx")) return runTarget(uri.fsPath);
  const doc = vscode.window.activeTextEditor?.document;
  if (!uri && doc?.languageId === "vex" && doc.uri.scheme === "file") {
    if (doc.isDirty) await doc.save();
    return runTarget(doc.uri.fsPath);
  }
  return requireProject(uri);
}

/** Saves every changed file, so that `vex` reads what the editor shows. */
async function saveAll(): Promise<void> {
  await vscode.workspace.saveAll(false);
}

/** Builds the project with the `vex.build` settings. */
export async function build(uri?: vscode.Uri): Promise<void> {
  const target = await buildTarget(uri);
  if (!target) return;
  await saveAll();
  await runVexTask("build", target);
}

/** Builds the project for a system picked from a list. */
export async function buildFor(uri?: vscode.Uri): Promise<void> {
  const target = await buildTarget(uri);
  if (!target) return;
  const system = await vscode.window.showQuickPick(targets, {
    title: "Build for",
    placeHolder: "The system to build for",
  });
  if (!system) return;
  await saveAll();
  const name = path.basename(target, ".vx");
  const out = `${name}-${system}${system.startsWith("windows") ? ".exe" : ""}`;
  await runVexTask("build", target, { args: ["--target", system, "-o", out], label: `build ${system}` });
}

/** Builds the project with or without debug information, whatever the setting says. */
export async function buildMode(mode: "debug" | "release", uri?: vscode.Uri): Promise<void> {
  const target = await buildTarget(uri);
  if (!target) return;
  await saveAll();
  await runVexTask("build", target, { mode, label: `build (${mode})` });
}

/** Checks the project for errors without building it. */
export async function check(uri?: vscode.Uri): Promise<void> {
  const target = await buildTarget(uri);
  if (!target) return;
  await saveAll();
  await runVexTask("check", target);
}

/** Runs the active file's program with arguments typed by the user. */
export async function runWithArgs(context: vscode.ExtensionContext): Promise<void> {
  const last = context.workspaceState.get<string>("vex.lastArgs", "");
  const typed = await vscode.window.showInputBox({
    title: "Run Vex Program with Arguments",
    prompt: "Arguments for the program, separated by spaces",
    value: last,
  });
  if (typed === undefined) return;
  await context.workspaceState.update("vex.lastArgs", typed);
  await runActive("run", splitArgs(typed));
}

/** Runs every test of the project. */
export async function testProject(uri?: vscode.Uri): Promise<void> {
  const project = requireProject(uri);
  if (!project) return;
  await saveAll();
  await runVexTask("test", project);
}

/** Runs one test of [file] by name, in the terminal panel. */
export async function runTestByName(file: string, name: string): Promise<void> {
  await saveAll();
  const project = runTarget(file);
  await runVexTask("test", project, { args: ["-filter", name], label: `test ${name}` });
}

/** Formats every .vx file of the project with `vex fmt`. */
export async function formatProject(uri?: vscode.Uri): Promise<void> {
  const project = requireProject(uri);
  if (!project) return;
  await saveAll();
  await runVexTask("fmt", project, { label: "fmt" });
}

/** Writes the project's API documentation and opens it in the browser. */
export async function generateDocs(uri?: vscode.Uri): Promise<void> {
  const project = requireProject(uri);
  if (!project) return;
  await saveAll();
  const out = await vscode.window.withProgress(
    { location: vscode.ProgressLocation.Notification, title: "Vex: writing the documentation" },
    () => execVex(["doc", project, "-o", path.join(project, "doc")], project),
  );
  if (out.startError) return showMissingVex(out.startError);
  if (!out.ok) {
    void vscode.window.showErrorMessage(`Vex: ${firstLine(out.stderr || out.stdout) || "vex doc failed"}`);
    return;
  }
  const index = path.join(project, "doc", "index.html");
  if (fs.existsSync(index)) await vscode.env.openExternal(vscode.Uri.file(index));
}

/** Creates a project with `vex new` in a folder the user picks, and opens it. */
export async function newProject(): Promise<void> {
  const kind = await vscode.window.showQuickPick(
    [
      { label: "Program", description: "main.vx with fn main() and a test", lib: false },
      { label: "Package", description: "a library for other projects to import", lib: true },
    ],
    { title: "New Vex Project" },
  );
  if (!kind) return;
  const name = await vscode.window.showInputBox({
    title: "New Vex Project",
    prompt: "The project's name",
    placeHolder: "myapp",
    validateInput: (v) => (/^[a-z][a-z0-9_]*$/.test(v) ? undefined : "Use lowercase letters, digits and _, starting with a letter"),
  });
  if (!name) return;
  const picked = await vscode.window.showOpenDialog({
    canSelectFiles: false,
    canSelectFolders: true,
    canSelectMany: false,
    openLabel: "Create Here",
    title: `Folder to create ${name} in`,
    defaultUri: vscode.workspace.workspaceFolders?.[0]?.uri,
  });
  if (!picked) return;
  const parent = picked[0].fsPath;
  const failure = await createProject(parent, name, kind.lib);
  if (failure !== undefined) {
    if (failure !== "") void vscode.window.showErrorMessage(`Vex: ${failure}`);
    return;
  }
  const folder = vscode.Uri.file(path.join(parent, name));
  const here = "Open";
  const other = "Open in New Window";
  const choice = await vscode.window.showInformationMessage(`Vex: created ${name}.`, here, other);
  if (choice) await vscode.commands.executeCommand("vscode.openFolder", folder, { forceNewWindow: choice === other });
}

/**
 * Creates the project [name] in the folder [parent] with `vex new`. Returns
 * nothing when it worked, and otherwise why it failed, or an empty string
 * when the failure was already shown.
 */
export async function createProject(parent: string, name: string, lib: boolean): Promise<string | undefined> {
  const out = await execVex(["new", ...(lib ? ["--lib"] : []), name], parent);
  if (out.startError) {
    await showMissingVex(out.startError);
    return "";
  }
  if (!out.ok) return firstLine(out.stderr || out.stdout) || "vex new failed";
  return undefined;
}

/** Adds a dependency to the project with `vex get`. */
export async function addDependency(uri?: vscode.Uri): Promise<void> {
  const project = requireProject(uri);
  if (!project) return;
  const repo = await vscode.window.showInputBox({
    title: "Add Vex Dependency",
    prompt: "The repository, with an optional @version",
    placeHolder: "https://github.com/ann/charts@0.3.1",
    validateInput: (v) => (v.trim() === "" ? "Type a repository" : undefined),
  });
  if (!repo) return;
  await runVexTask("get", undefined, { args: [repo.trim()], cwd: project, label: "get" });
}

/** Downloads the dependencies `package.toml` lists and writes `package.lock` again. */
export async function getDependencies(uri?: vscode.Uri): Promise<void> {
  const project = requireProject(uri);
  if (!project) return;
  await runVexTask("get", undefined, { cwd: project, label: "get" });
}

/** Checks the tools Vex builds with. */
export async function doctor(): Promise<void> {
  await runVexTask("doctor", undefined, { args: ["-v"], cwd: activeProject(), label: "doctor" });
}

/** Opens `vex repl` in a terminal. */
export function repl(): void {
  const terminal = vscode.window.createTerminal({
    name: "Vex REPL",
    shellPath: vexPath(),
    shellArgs: ["repl"],
    cwd: activeProject(),
    env: stringEnv(),
    iconPath: new vscode.ThemeIcon("terminal"),
  });
  terminal.show();
}

/** Returns the `vex.env` setting as a plain map. */
function stringEnv(): Record<string, string> {
  const env: Record<string, string> = {};
  const all = vexEnv();
  const extra = vscode.workspace.getConfiguration("vex").get<Record<string, string>>("env", {});
  for (const k of Object.keys(extra)) {
    const v = all[k];
    if (typeof v === "string") env[k] = v;
  }
  return env;
}

/** Builds the project for a board and runs it there over SSH. */
export async function deploy(uri?: vscode.Uri): Promise<void> {
  const project = requireProject(uri);
  if (!project) return;
  await saveAll();
  const manifest = path.join(project, "package.toml");
  const named = fs.existsSync(manifest) && /^\s*\[deploy\]/m.test(fs.readFileSync(manifest, "utf8"));
  if (named) {
    await runVexTask("deploy", project);
    return;
  }
  const host = await vscode.window.showInputBox({
    title: "Deploy Vex Program",
    prompt: "The board, as user@host, with an optional :folder",
    placeHolder: "pi@raspberrypi.local:/home/pi/apps",
    validateInput: (v) => (v.trim() === "" ? "Type the board's address" : undefined),
  });
  if (!host) return;
  const system = await vscode.window.showQuickPick(["linux-arm64", "linux-armv7", "linux-x64"], {
    title: "The board's system",
  });
  if (!system) return;
  await runVexTask("deploy", project, { args: ["--target", system], host: host.trim(), label: "deploy" });
}

/** Shows the C code `vex` generates for the active file's program. */
export async function showGeneratedC(): Promise<void> {
  const file = await activeVexFile();
  if (!file) return;
  const target = runTarget(file);
  const out = await vscode.window.withProgress(
    { location: vscode.ProgressLocation.Window, title: "Vex: generating C" },
    () => execVex(["emit-c", target], path.dirname(file)),
  );
  if (out.startError) return showMissingVex(out.startError);
  if (!out.ok) {
    void vscode.window.showErrorMessage(`Vex: ${firstLine(out.stderr) || "vex emit-c failed"}`);
    return;
  }
  const doc = await vscode.workspace.openTextDocument({ language: "c", content: out.stdout });
  await vscode.window.showTextDocument(doc, { preview: true, viewColumn: vscode.ViewColumn.Beside });
}

/** Writes Vex declarations for a C header picked by the user and opens them. */
export async function bindHeader(uri?: vscode.Uri): Promise<void> {
  let header = uri?.fsPath;
  if (!header) {
    const picked = await vscode.window.showOpenDialog({
      canSelectMany: false,
      openLabel: "Bind",
      title: "C header to bind",
      filters: { "C headers": ["h"] },
    });
    if (!picked) return;
    header = picked[0].fsPath;
  }
  const out = await vscode.window.withProgress(
    { location: vscode.ProgressLocation.Notification, title: `Vex: binding ${path.basename(header)}` },
    () => execVex(["bind", "c", header], path.dirname(header)),
  );
  if (out.startError) return showMissingVex(out.startError);
  if (!out.ok) {
    void vscode.window.showErrorMessage(`Vex: ${firstLine(out.stderr) || "vex bind failed"}`);
    return;
  }
  const doc = await vscode.workspace.openTextDocument({ language: "vex", content: out.stdout });
  await vscode.window.showTextDocument(doc);
}

/** Shows the version of `vex` and where it was found. */
export async function showVersion(): Promise<void> {
  const version = await vexVersion();
  if (version === undefined) return showMissingVex();
  void vscode.window.showInformationMessage(`Vex ${version} (${vexPath()})`);
}

/** Opens the Vex documentation in the browser. */
export async function openDocs(): Promise<void> {
  await vscode.env.openExternal(vscode.Uri.parse(docsUrl));
}

/** Shows the Vex commands in a list, as the status bar item does when clicked. */
export async function showCommands(): Promise<void> {
  const items: (vscode.QuickPickItem & { command?: string })[] = [
    { label: "$(play) Run", command: "vex.run" },
    { label: "$(debug-alt) Debug", command: "vex.debug" },
    { label: "$(beaker) Run Tests in Project", command: "vex.testProject" },
    { label: "$(tools) Build", command: "vex.build" },
    { label: "$(device-desktop) Build for Another System...", command: "vex.buildFor" },
    { label: "$(check) Check for Errors", command: "vex.check" },
    { label: "$(json) Format Project", command: "vex.formatProject" },
    { label: "", kind: vscode.QuickPickItemKind.Separator },
    { label: "$(new-folder) New Project...", command: "vex.newProject" },
    { label: "$(package) Add Dependency...", command: "vex.addDependency" },
    { label: "$(cloud-download) Get Dependencies", command: "vex.getDependencies" },
    { label: "$(book) Generate Documentation", command: "vex.generateDocs" },
    { label: "$(terminal) Open REPL", command: "vex.repl" },
    { label: "$(circuit-board) Select Run Target...", command: "vex.selectTarget" },
    { label: "$(rocket) Deploy to a Board...", command: "vex.deploy" },
    { label: "", kind: vscode.QuickPickItemKind.Separator },
    { label: "$(pulse) Run Doctor", command: "vex.doctor" },
    { label: "$(refresh) Restart Language Server", command: "vex.restartServer" },
    { label: "$(output) Show Language Server Output", command: "vex.showOutput" },
    { label: "$(info) Show Version", command: "vex.showVersion" },
    { label: "$(link-external) Open Documentation", command: "vex.openDocs" },
  ];
  const picked = await vscode.window.showQuickPick(items, { title: "Vex", placeHolder: "Pick a command" });
  if (picked?.command) await vscode.commands.executeCommand(picked.command);
}

/** Returns the first line of [text] that isn't blank, without the `error:` in front. */
function firstLine(text: string): string {
  const line = text.split(/\r?\n/).find((l) => l.trim() !== "") ?? "";
  return line.replace(/^error:\s*/, "").trim();
}
