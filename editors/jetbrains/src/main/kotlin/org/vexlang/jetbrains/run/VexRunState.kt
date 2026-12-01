package org.vexlang.jetbrains.run

import com.intellij.execution.ExecutionException
import com.intellij.execution.configurations.CommandLineState
import com.intellij.execution.process.KillableColoredProcessHandler
import com.intellij.execution.process.ProcessHandler
import com.intellij.execution.process.ProcessTerminatedListener
import com.intellij.execution.runners.ExecutionEnvironment
import org.vexlang.jetbrains.Vex

/// Runs `vex run` in the Run tool window.
class VexRunState(private val config: VexRunConfiguration, environment: ExecutionEnvironment) :
    CommandLineState(environment) {

    init {
        consoleBuilder.addFilter(VexErrorFilter(config.project, config.resolvedWorkingDirectory()))
    }

    override fun startProcess(): ProcessHandler = startVex(config)
}

/// Starts the configuration's command, explaining a missing `vex`.
internal fun startVex(config: VexRunConfiguration): ProcessHandler {
    val line = config.commandLine()
    val handler = try {
        KillableColoredProcessHandler(line)
    } catch (e: ExecutionException) {
        throw ExecutionException(
            "Couldn't start ${Vex.describe(line.exePath)}: ${e.message}. " +
                "Install Vex or set its path in Settings | Languages & Frameworks | Vex.",
            e,
        )
    }
    ProcessTerminatedListener.attach(handler)
    return handler
}
