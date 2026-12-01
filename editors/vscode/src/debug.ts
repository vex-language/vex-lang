import * as vscode from "vscode";
import { activeVexFile, hasCommand, runTarget, showMissingVex, vexPath } from "./vex";

/** Fills in a launch configuration when there is no launch.json, or when it leaves out the program. */
export class VexDebugConfigurationProvider implements vscode.DebugConfigurationProvider {
  async resolveDebugConfiguration(
    _folder: vscode.WorkspaceFolder | undefined,
    config: vscode.DebugConfiguration,
  ): Promise<vscode.DebugConfiguration | undefined> {
    if (!config.type && !config.request && !config.name) {
      config.type = "vex";
      config.request = "launch";
      config.name = "Debug Vex program";
    }
    if (!config.program) {
      const file = await activeVexFile();
      if (!file) return undefined;
      config.program = runTarget(file);
    }
    return config;
  }

  async resolveDebugConfigurationWithSubstitutedVariables(
    _folder: vscode.WorkspaceFolder | undefined,
    config: vscode.DebugConfiguration,
  ): Promise<vscode.DebugConfiguration | undefined> {
    const vex = vexPath();
    if (!(await hasCommand(vex, "version"))) {
      await showMissingVex(vex);
      return undefined;
    }
    if (!(await hasCommand(vex, "dap"))) {
      void vscode.window.showErrorMessage(
        "Vex: this vex has no debugger (vex dap). Update Vex to debug from the editor.",
      );
      return undefined;
    }
    return config;
  }
}

/** Starts `vex dap`, the debug adapter, which talks over standard input and output. */
export class VexDebugAdapterFactory implements vscode.DebugAdapterDescriptorFactory {
  createDebugAdapterDescriptor(): vscode.DebugAdapterDescriptor {
    return new vscode.DebugAdapterExecutable(vexPath(), ["dap"]);
  }
}

/** Starts debugging the active file's project, or the file when it has no project. */
export async function debugActive(): Promise<void> {
  const file = await activeVexFile();
  if (!file) return;
  await vscode.debug.startDebugging(vscode.workspace.getWorkspaceFolder(vscode.Uri.file(file)), {
    type: "vex",
    request: "launch",
    name: "Debug Vex program",
    program: runTarget(file),
  });
}
