package org.vexlang.jetbrains

import com.intellij.openapi.util.IconLoader
import com.intellij.openapi.vfs.VirtualFile
import java.nio.file.Files
import java.nio.file.Path
import javax.swing.Icon

/// Helpers shared by the plugin's features.
object Vex {
    /// The icon of `.vx` files and Vex run configurations.
    val icon: Icon = IconLoader.getIcon("/icons/vex.svg", Vex::class.java)

    /// The extension of Vex source files, without the dot.
    const val EXTENSION = "vx"

    /// Returns the `vex` executable from the settings, or `vex` to look it up on the PATH.
    fun executable(): String {
        val configured = VexSettings.getInstance().vexPath.trim()
        if (configured.isEmpty()) return "vex"
        if (configured == "~" || configured.startsWith("~/") || configured.startsWith("~\\")) {
            return System.getProperty("user.home") + configured.substring(1)
        }
        return configured
    }

    /// Reports whether [file] is a Vex source file.
    fun isVexFile(file: VirtualFile?): Boolean =
        file != null && !file.isDirectory && file.extension == EXTENSION

    /// Returns the nearest folder at or above [dir] that holds a `package.toml`, if any.
    fun projectRoot(dir: Path): Path? {
        var d: Path? = dir.toAbsolutePath()
        while (d != null) {
            if (Files.isRegularFile(d.resolve("package.toml"))) return d
            d = d.parent
        }
        return null
    }

    /// Returns what `vex run` and `vex dap` should get for [file]: its project folder, or the file itself.
    fun runTarget(file: Path): Path = projectRoot(file.toAbsolutePath().parent) ?: file.toAbsolutePath()

    /// Returns the folder a command on [target] runs in: its project folder, or the folder that holds it.
    fun workingDirectory(target: Path): Path {
        if (Files.isDirectory(target)) return target
        val parent = target.toAbsolutePath().parent
        return projectRoot(parent) ?: parent
    }

    /// Returns where [vex] is looked for, for error messages.
    fun describe(vex: String): String = if (vex == "vex") "vex on the PATH" else "vex at $vex"
}
