package org.vexlang.jetbrains.run

import com.intellij.execution.ExecutionException
import com.intellij.execution.Executor
import com.intellij.execution.configuration.EnvironmentVariablesData
import com.intellij.execution.configurations.ConfigurationFactory
import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.execution.configurations.LocatableConfigurationBase
import com.intellij.execution.configurations.RunConfiguration
import com.intellij.execution.configurations.RunProfileState
import com.intellij.execution.configurations.RuntimeConfigurationError
import com.intellij.execution.runners.ExecutionEnvironment
import com.intellij.openapi.options.SettingsEditor
import com.intellij.openapi.project.Project
import com.intellij.util.execution.ParametersListUtil
import org.vexlang.jetbrains.Vex
import java.nio.file.Files
import java.nio.file.Path
import java.nio.file.Paths

/// A run configuration that runs `vex run` or `vex test` on a file or project folder.
class VexRunConfiguration(project: Project, factory: ConfigurationFactory, name: String) :
    LocatableConfigurationBase<VexRunConfigurationOptions>(project, factory, name) {

    public override fun getOptions(): VexRunConfigurationOptions = super.getOptions() as VexRunConfigurationOptions

    var command: VexCommand
        get() = VexCommand.of(options.command)
        set(value) {
            options.command = value.id
        }

    var target: String
        get() = options.target ?: ""
        set(value) {
            options.target = value
        }

    var vexArgs: String
        get() = options.vexArgs ?: ""
        set(value) {
            options.vexArgs = value
        }

    var programArgs: String
        get() = options.programArgs ?: ""
        set(value) {
            options.programArgs = value
        }

    var workingDirectory: String
        get() = options.workingDirectory ?: ""
        set(value) {
            options.workingDirectory = value
        }

    var env: EnvironmentVariablesData
        get() = EnvironmentVariablesData.create(options.env, options.passParentEnv)
        set(value) {
            options.env = value.envs.toMutableMap()
            options.passParentEnv = value.isPassParentEnvs
        }

    override fun getConfigurationEditor(): SettingsEditor<out RunConfiguration> = VexRunConfigurationEditor(project)

    override fun checkConfiguration() {
        if (target.isBlank()) throw RuntimeConfigurationError("Choose a .vx file or project folder.")
        if (!Files.exists(Paths.get(target))) throw RuntimeConfigurationError("$target doesn't exist.")
    }

    override fun getState(executor: Executor, environment: ExecutionEnvironment): RunProfileState = when (command) {
        VexCommand.RUN -> VexRunState(this, environment)
        VexCommand.TEST -> VexTestState(this, environment)
    }

    override fun suggestedName(): String? {
        if (target.isBlank()) return null
        val file = Paths.get(target).fileName?.toString() ?: return null
        return if (command == VexCommand.TEST) "Tests in $file" else file
    }

    /// Returns the folder the command runs in.
    fun resolvedWorkingDirectory(): Path =
        if (workingDirectory.isNotBlank()) Paths.get(workingDirectory) else Vex.workingDirectory(Paths.get(target))

    /// Returns the command line: `vex <command> [vex args] <target> [-- program args]`.
    fun commandLine(): GeneralCommandLine {
        if (target.isBlank()) throw ExecutionException("Choose a .vx file or project folder to run.")
        val line = GeneralCommandLine(Vex.executable(), command.id)
            .withParameters(ParametersListUtil.parse(vexArgs))
            .withParameters(target)
            .withWorkDirectory(resolvedWorkingDirectory().toFile())
            .withCharset(Charsets.UTF_8)
        val programArgs = ParametersListUtil.parse(programArgs)
        if (command == VexCommand.RUN && programArgs.isNotEmpty()) line.withParameters("--").withParameters(programArgs)
        env.configureCommandLine(line, true)
        return line
    }
}
