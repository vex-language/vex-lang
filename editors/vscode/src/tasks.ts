import * as path from "node:path";
import * as vscode from "vscode";
import { activeVexFile, runTarget, vexPath } from "./vex";

/** The `vex` commands a task can run. */
export const taskCommands = ["build", "run", "test", "check", "fmt", "doc", "get", "doctor", "deploy"] as const;
export type TaskCommand = (typeof taskCommands)[number];

/** The settings of a `vex` task in tasks.json. */
export interface VexTaskDefinition extends vscode.TaskDefinition {
  command: TaskCommand;
  target?: string;
  args?: string[];
  programArgs?: string[];
  /** Builds with or without debug information, whatever the `vex.build.mode` setting says. */
  mode?: "debug" | "release";
  /** The board `vex deploy` copies the program to. */
  host?: string;
}

// Commands that work on the folder they run in and take no file or folder.
const withoutTarget: ReadonlySet<TaskCommand> = new Set(["get", "doctor"]);

/** Returns the flags the `vex.build` settings add to `vex build`, `run` and `test`. */
export function buildFlags(command: TaskCommand, mode?: "debug" | "release"): string[] {
  const config = vscode.workspace.getConfiguration("vex");
  const flags: string[] = [];
  if (command !== "build" && command !== "run" && command !== "test") return flags;
  if ((mode ?? config.get<string>("build.mode", "release")) === "debug") flags.push("--debug");
  const sanitizers = config.get<string[]>("build.sanitizers", []);
  if (sanitizers.length > 0) flags.push(`--sanitize=${sanitizers.join(",")}`);
  if (command === "build") {
    const target = config.get<string>("build.target", "").trim();
    if (target !== "") flags.push("--target", target);
  }
  if (command === "test") {
    const timeout = config.get<number>("test.timeout", 30);
    if (timeout !== 30) flags.push("-timeout", String(timeout));
  }
  return flags;
}

/** Returns a task that runs `vex <command>` on [definition]'s target, or on the workspace folder. */
export function makeTask(
  definition: VexTaskDefinition,
  scope: vscode.WorkspaceFolder | vscode.TaskScope,
  name?: string,
  cwdOverride?: string,
): vscode.Task {
  const folder = typeof scope === "object" ? scope.uri.fsPath : undefined;
  const target = withoutTarget.has(definition.command) ? undefined : (definition.target ?? folder);
  const flags = [...buildFlags(definition.command, definition.mode), ...(definition.args ?? [])];
  const programArgs = definition.programArgs ?? [];
  const args = [
    definition.command,
    ...flags,
    ...(target ? [target] : []),
    ...(definition.host ? [definition.host] : []),
    ...(programArgs.length > 0 ? ["--", ...programArgs] : []),
  ];
  const cwd =
    cwdOverride ??
    folder ??
    (definition.target?.endsWith(".vx") ? path.dirname(definition.target) : definition.target);
  const task = new vscode.Task(
    definition,
    scope,
    name ?? definition.command,
    "vex",
    new vscode.ProcessExecution(vexPath(), args, { ...(cwd ? { cwd } : {}), env: stringEnv() }),
    "$vex",
  );
  if (definition.command === "build") task.group = vscode.TaskGroup.Build;
  if (definition.command === "test") task.group = vscode.TaskGroup.Test;
  task.presentationOptions = { reveal: vscode.TaskRevealKind.Always, clear: true };
  return task;
}

/** Returns the `vex.env` setting as the plain map a task takes. */
function stringEnv(): Record<string, string> {
  const extra = vscode.workspace.getConfiguration("vex").get<Record<string, string>>("env", {});
  const env: Record<string, string> = {};
  for (const [k, v] of Object.entries(extra)) {
    if (typeof v === "string") env[k] = v;
  }
  return env;
}

/** Provides the `vex` tasks of each workspace folder. */
export class VexTaskProvider implements vscode.TaskProvider {
  provideTasks(): vscode.Task[] {
    const tasks: vscode.Task[] = [];
    for (const folder of vscode.workspace.workspaceFolders ?? []) {
      for (const command of ["build", "run", "test", "check", "fmt", "doc"] as const) {
        tasks.push(makeTask({ type: "vex", command }, folder));
      }
    }
    return tasks;
  }

  resolveTask(task: vscode.Task): vscode.Task | undefined {
    const definition = task.definition as VexTaskDefinition;
    if (!taskCommands.includes(definition.command)) return undefined;
    const scope = task.scope ?? vscode.TaskScope.Workspace;
    return makeTask(definition, scope, task.name);
  }
}

/** Runs `vex <command>` on [target] in the terminal panel, as a task. */
export async function runVexTask(
  command: TaskCommand,
  target: string | undefined,
  options: {
    args?: string[];
    programArgs?: string[];
    cwd?: string;
    label?: string;
    mode?: "debug" | "release";
    host?: string;
  } = {},
): Promise<vscode.TaskExecution> {
  const where = target ?? options.cwd;
  const folder = where ? vscode.workspace.getWorkspaceFolder(vscode.Uri.file(where)) : undefined;
  const task = makeTask(
    {
      type: "vex",
      command,
      target,
      args: options.args,
      programArgs: options.programArgs,
      mode: options.mode,
      host: options.host,
    },
    folder ?? vscode.TaskScope.Workspace,
    options.label ?? (target ? `${command} ${path.basename(target)}` : command),
    options.cwd,
  );
  return vscode.tasks.executeTask(task);
}

/** Runs `vex run` or `vex test` on the active file's project, or on the file when it has no project. */
export async function runActive(command: "run" | "test", programArgs?: string[]): Promise<void> {
  const file = await activeVexFile();
  if (!file) return;
  const target = command === "run" ? runTarget(file) : file;
  await runVexTask(command, target, { programArgs });
}
