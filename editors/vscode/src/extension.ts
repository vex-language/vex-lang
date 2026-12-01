import * as vscode from "vscode";
import { Server } from "./client";
import { debugActive, VexDebugAdapterFactory, VexDebugConfigurationProvider } from "./debug";
import { runActive, VexTaskProvider } from "./tasks";
import { VexTests } from "./testing";

let server: Server | undefined;

export async function activate(context: vscode.ExtensionContext): Promise<void> {
  server = new Server();
  context.subscriptions.push(
    server,
    vscode.commands.registerCommand("vex.run", () => runActive("run")),
    vscode.commands.registerCommand("vex.test", () => runActive("test")),
    vscode.commands.registerCommand("vex.debug", () => debugActive()),
    vscode.commands.registerCommand("vex.restartServer", () => server?.restart()),
    vscode.tasks.registerTaskProvider("vex", new VexTaskProvider()),
    vscode.debug.registerDebugConfigurationProvider("vex", new VexDebugConfigurationProvider()),
    vscode.debug.registerDebugAdapterDescriptorFactory("vex", new VexDebugAdapterFactory()),
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration("vex.path") || e.affectsConfiguration("vex.server")) void server?.restart();
    }),
  );
  if (vscode.workspace.getConfiguration("vex").get<boolean>("test.enabled", true)) {
    context.subscriptions.push(new VexTests());
  }
  await server.start();
}

export async function deactivate(): Promise<void> {
  await server?.stop();
}
