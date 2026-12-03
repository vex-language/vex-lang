import * as vscode from "vscode";
import type { LanguageClient } from "vscode-languageclient/node";
import { Server } from "./client";
import * as commands from "./commands";
import { debugActive, debugTest, VexDebugAdapterFactory, VexDebugConfigurationProvider } from "./debug";
import { VexCodeLensProvider, VexSymbolProvider } from "./editor";
import { VexStatus } from "./status";
import { RunTargets } from "./target";
import { runActive, runVexTask, VexTaskProvider } from "./tasks";
import { VexTests } from "./testing";
import { activeProject, activeVexFile, forgetVex, runTarget, vexPath } from "./vex";

let server: Server | undefined;

const selector: vscode.DocumentSelector = [
  { scheme: "file", language: "vex" },
  { scheme: "untitled", language: "vex" },
];

/** What other extensions, such as Vex UI, get from this one. */
export interface VexApi {
  /** Returns the project of the active editor, or of the first workspace folder. */
  activeProject(): string | undefined;
  /** Returns the `vex` executable that the extension runs. */
  vexPath(): string;
  /** Returns the client of the running language server, if it runs. */
  client(): LanguageClient | undefined;
}

/** What the extension's own tests reach into, besides [VexApi]. */
export interface Internals extends VexApi {
  runAllTests(): Promise<Record<string, string>>;
  createProject(parent: string, name: string, lib: boolean): Promise<string | undefined>;
  serverHasOutline(): boolean;
}

export async function activate(context: vscode.ExtensionContext): Promise<Internals> {
  server = new Server();
  const status = new VexStatus();
  const lenses = new VexCodeLensProvider();
  const targets = new RunTargets(context.workspaceState);
  // Runs on the picked target: this computer, or a board over SSH.
  const run = async (): Promise<void> => {
    const target = targets.current;
    if (target.kind === "local") return runActive("run");
    const file = await activeVexFile();
    if (!file) return;
    await runVexTask("deploy", runTarget(file), {
      args: ["--target", target.system],
      host: target.host,
      label: `run on ${target.host}`,
    });
  };
  const register = (name: string, run: (...args: never[]) => unknown): vscode.Disposable =>
    vscode.commands.registerCommand(name, run as (...args: unknown[]) => unknown);

  context.subscriptions.push(
    server,
    status,
    targets,
    register("vex.run", run),
    register("vex.selectTarget", () => targets.select()),
    register("vex.runWithArgs", () => commands.runWithArgs(context)),
    register("vex.debug", () => debugActive()),
    register("vex.test", () => runActive("test")),
    register("vex.testProject", (uri?: vscode.Uri) => commands.testProject(uri)),
    register("vex.runTest", (file: string, name: string) => commands.runTestByName(file, name)),
    register("vex.debugTest", (file: string, name: string) => debugTest(file, name)),
    register("vex.build", (uri?: vscode.Uri) => commands.build(uri)),
    register("vex.buildDebug", (uri?: vscode.Uri) => commands.buildMode("debug", uri)),
    register("vex.buildRelease", (uri?: vscode.Uri) => commands.buildMode("release", uri)),
    register("vex.buildFor", (uri?: vscode.Uri) => commands.buildFor(uri)),
    register("vex.check", (uri?: vscode.Uri) => commands.check(uri)),
    register("vex.formatProject", (uri?: vscode.Uri) => commands.formatProject(uri)),
    register("vex.generateDocs", (uri?: vscode.Uri) => commands.generateDocs(uri)),
    register("vex.newProject", () => commands.newProject()),
    register("vex.addDependency", (uri?: vscode.Uri) => commands.addDependency(uri)),
    register("vex.getDependencies", (uri?: vscode.Uri) => commands.getDependencies(uri)),
    register("vex.doctor", () => commands.doctor()),
    register("vex.repl", () => commands.repl()),
    register("vex.deploy", (uri?: vscode.Uri) => commands.deploy(uri)),
    register("vex.showGeneratedC", () => commands.showGeneratedC()),
    register("vex.bindHeader", (uri?: vscode.Uri) => commands.bindHeader(uri)),
    register("vex.showVersion", () => commands.showVersion()),
    register("vex.showCommands", () => commands.showCommands()),
    register("vex.openDocs", () => commands.openDocs()),
    register("vex.restartServer", () => server?.restart()),
    register("vex.showOutput", () => server?.showOutput()),
    vscode.tasks.registerTaskProvider("vex", new VexTaskProvider()),
    vscode.debug.registerDebugConfigurationProvider("vex", new VexDebugConfigurationProvider()),
    vscode.debug.registerDebugAdapterDescriptorFactory("vex", new VexDebugAdapterFactory()),
    vscode.languages.registerDocumentSymbolProvider(selector, new VexSymbolProvider(() => server?.hasOutline ?? false), { label: "Vex" }),
    vscode.languages.registerCodeLensProvider(selector, lenses),
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration("vex.path")) forgetVex();
      if (e.affectsConfiguration("vex.path") || e.affectsConfiguration("vex.env")) void status.refresh();
      if (
        e.affectsConfiguration("vex.path") ||
        e.affectsConfiguration("vex.env") ||
        e.affectsConfiguration("vex.server")
      ) {
        void server?.restart();
      }
      if (e.affectsConfiguration("vex.codeLens")) lenses.refresh();
    }),
    vscode.extensions.onDidChange(() => lenses.refresh()),
  );
  // In an untrusted folder nothing runs vex until the user trusts it.
  let tests: VexTests | undefined;
  const startTools = async (): Promise<void> => {
    if (vscode.workspace.getConfiguration("vex").get<boolean>("test.enabled", true)) {
      tests = new VexTests();
      context.subscriptions.push(tests);
    }
    await server?.start();
    await status.refresh();
  };
  if (vscode.workspace.isTrusted) {
    await startTools();
  } else {
    context.subscriptions.push(vscode.workspace.onDidGrantWorkspaceTrust(() => void startTools()));
  }
  return {
    activeProject: () => activeProject(),
    vexPath,
    client: () => server?.languageClient,
    runAllTests: async () => (tests ? tests.runAllForTest() : {}),
    createProject: commands.createProject,
    serverHasOutline: () => server?.hasOutline ?? false,
  };
}

export async function deactivate(): Promise<void> {
  await server?.stop();
}
