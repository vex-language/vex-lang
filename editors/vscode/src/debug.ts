import * as vscode from "vscode";
import { activeVexFile, execVex, hasCommand, runTarget, showMissingVex, vexEnv, vexPath } from "./vex";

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
    if (!(await hasCommand("version"))) {
      await showMissingVex();
      return undefined;
    }
    if (!(await hasCommand("dap"))) {
      void vscode.window.showErrorMessage(
        "Vex: this vex has no debugger (vex dap). Update Vex to debug from the editor.",
      );
      return undefined;
    }
    if (typeof config.test === "string" && !(await canDebugTests())) {
      void vscode.window.showErrorMessage("Vex: this vex can't debug tests yet. Update Vex to debug a test.");
      return undefined;
    }
    return config;
  }
}

/** Starts `vex dap`, the debug adapter, which talks over standard input and output. */
export class VexDebugAdapterFactory implements vscode.DebugAdapterDescriptorFactory {
  createDebugAdapterDescriptor(): vscode.DebugAdapterDescriptor {
    const env: Record<string, string> = {};
    for (const [k, v] of Object.entries(vexEnv())) {
      if (typeof v === "string") env[k] = v;
    }
    return new vscode.DebugAdapterExecutable(vexPath(), ["dap"], { env });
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

/** Reports whether `vex dap` takes the `test` launch argument. */
export async function canDebugTests(): Promise<boolean> {
  const help = await execVex(["help", "dap"], undefined, 10000);
  return help.ok && /^\s*test\s/m.test(help.stdout + help.stderr);
}

/** Starts debugging the tests of [file] whose names contain [name], or all of them when it is empty. */
export async function debugTest(file: string, name: string, options?: vscode.DebugSessionOptions): Promise<boolean> {
  await vscode.workspace.saveAll(false);
  return vscode.debug.startDebugging(
    vscode.workspace.getWorkspaceFolder(vscode.Uri.file(file)),
    {
      type: "vex",
      request: "launch",
      name: name === "" ? "Debug Vex tests" : `Debug test ${name}`,
      program: file,
      test: name,
    },
    options,
  );
}
