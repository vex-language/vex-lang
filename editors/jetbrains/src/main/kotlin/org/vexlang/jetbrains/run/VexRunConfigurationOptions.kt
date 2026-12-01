package org.vexlang.jetbrains.run

import com.intellij.execution.configurations.LocatableRunConfigurationOptions

/// The stored fields of a [VexRunConfiguration].
class VexRunConfigurationOptions : LocatableRunConfigurationOptions() {
    /// `run` or `test`, the vex command to run.
    var command by string(VexCommand.RUN.id)

    /// The `.vx` file or project folder the command gets.
    var target by string("")

    /// Flags placed before the target, such as `--debug` or `-filter name`.
    var vexArgs by string("")

    /// Arguments passed to the program after `--`; `vex run` only.
    var programArgs by string("")

    /// The folder the command runs in; empty for the target's project folder.
    var workingDirectory by string("")

    /// More environment variables for the command and the program.
    var env by map<String, String>()

    /// Whether the IDE's own environment is passed on as well.
    var passParentEnv by property(true)
}

/// A vex command that a [VexRunConfiguration] can run.
enum class VexCommand(val id: String, val title: String) {
    RUN("run", "vex run"),
    TEST("test", "vex test");

    override fun toString(): String = title

    companion object {
        /// Returns the command named [id], or [RUN].
        fun of(id: String?): VexCommand = entries.firstOrNull { it.id == id } ?: RUN
    }
}
