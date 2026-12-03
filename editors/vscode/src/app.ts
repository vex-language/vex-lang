import * as fs from "node:fs";
import * as path from "node:path";

/** The extension that runs and debugs app projects on devices. */
export const vexUiExtension = "vex-language.vex-ui";

/**
 * Reports whether [project] is an app project: its package.toml has an
 * `[app]` section, or `ios` or `android` folders sit beside it.
 */
export function isAppProject(project: string | undefined): boolean {
  if (!project) return false;
  for (const folder of ["ios", "android"]) {
    try {
      if (fs.statSync(path.join(project, folder)).isDirectory()) return true;
    } catch {
      // No such folder.
    }
  }
  try {
    return /^\s*\[app\]\s*$/m.test(fs.readFileSync(path.join(project, "package.toml"), "utf8"));
  } catch {
    return false;
  }
}
