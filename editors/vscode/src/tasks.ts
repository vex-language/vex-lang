import * as path from "node:path";
import * as vscode from "vscode";
import { activeVexFile, runTarget, vexPath } from "./vex";

/** The settings of a `vex` task in tasks.json. */
interface VexTaskDefinition extends vscode.TaskDefinition {
  command: "build" | "run" | "test";
  target?: string;
  args?: string[];
}

const commands = ["build", "run", "test"] as const;

/** Returns a task that runs `vex <command>` on [target], or on the workspace folder when it is left out. */
function makeTask(
  definition: VexTaskDefinition,
  scope: vscode.WorkspaceFolder | vscode.TaskScope,
  name?: string,
): vscode.Task {
  const folder = typeof scope === "object" ? scope.uri.fsPath : undefined;
  const target = definition.target ?? folder;
  const args = [definition.command, ...(target ? [target] : []), ...(definition.args ?? [])];
  const cwd = folder ?? (definition.target?.endsWith(".vx") ? path.dirname(definition.target) : definition.target);
  const task = new vscode.Task(
    definition,
    scope,
    name ?? definition.command,
    "vex",
    new vscode.ProcessExecution(vexPath(), args, cwd ? { cwd } : {}),
    "$vex",
  );
  if (definition.command === "build") task.group = vscode.TaskGroup.Build;
  if (definition.command === "test") task.group = vscode.TaskGroup.Test;
  task.presentationOptions = { reveal: vscode.TaskRevealKind.Always, clear: true };
  return task;
}

/** Provides the `vex build`, `vex run` and `vex test` tasks of each workspace folder. */
export class VexTaskProvider implements vscode.TaskProvider {
  provideTasks(): vscode.Task[] {
    const tasks: vscode.Task[] = [];
    for (const folder of vscode.workspace.workspaceFolders ?? []) {
      for (const command of commands) {
        tasks.push(makeTask({ type: "vex", command }, folder));
      }
    }
    return tasks;
  }

  resolveTask(task: vscode.Task): vscode.Task | undefined {
    const definition = task.definition as VexTaskDefinition;
    if (!commands.includes(definition.command)) return undefined;
    const scope = task.scope ?? vscode.TaskScope.Workspace;
    return makeTask(definition, scope, task.name);
  }
}

/** Runs `vex <command>` on the active file's project, or on the file when it has no project. */
export async function runActive(command: "run" | "test"): Promise<void> {
  const file = await activeVexFile();
  if (!file) return;
  const target = command === "run" ? runTarget(file) : file;
  const folder = vscode.workspace.getWorkspaceFolder(vscode.Uri.file(file));
  const task = makeTask(
    { type: "vex", command, target },
    folder ?? vscode.TaskScope.Workspace,
    `${command} ${path.basename(target)}`,
  );
  await vscode.tasks.executeTask(task);
}
