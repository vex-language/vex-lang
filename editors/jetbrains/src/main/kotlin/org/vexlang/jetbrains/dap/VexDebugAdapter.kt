package org.vexlang.jetbrains.dap

import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.execution.configurations.RunConfiguration
import com.intellij.execution.configurations.RunConfigurationOptions
import com.intellij.execution.executors.DefaultDebugExecutor
import com.intellij.execution.process.ProcessHandler
import com.intellij.execution.runners.ExecutionEnvironment
import com.intellij.openapi.fileTypes.FileType
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.util.execution.ParametersListUtil
import com.redhat.devtools.lsp4ij.dap.DebugMode
import com.redhat.devtools.lsp4ij.dap.configurations.options.EnvironmentVariablesDataConfigurable
import com.redhat.devtools.lsp4ij.dap.configurations.options.FileOptionConfigurable
import com.redhat.devtools.lsp4ij.dap.configurations.options.WorkingDirectoryConfigurable
import com.redhat.devtools.lsp4ij.dap.definitions.DebugAdapterServerDefinition
import com.redhat.devtools.lsp4ij.dap.descriptors.DebugAdapterDescriptor
import com.redhat.devtools.lsp4ij.dap.descriptors.DebugAdapterDescriptorFactory
import com.redhat.devtools.lsp4ij.dap.descriptors.ServerReadyConfig
import org.vexlang.jetbrains.Vex
import java.nio.file.Files
import java.nio.file.Paths

/// Registers `vex dap`, the debug adapter, for `.vx` files.
class VexDebugAdapterFactory : DebugAdapterDescriptorFactory() {
    override fun createDebugAdapterDescriptor(
        options: RunConfigurationOptions,
        environment: ExecutionEnvironment,
    ): DebugAdapterDescriptor = VexDebugAdapterDescriptor(options, environment, serverDefinition)

    override fun isDebuggableFile(file: VirtualFile, project: Project): Boolean = Vex.isVexFile(file)

    // Running without the debugger is the Vex run configuration's job.
    override fun canRun(executorId: String): Boolean = executorId == DefaultDebugExecutor.EXECUTOR_ID

    // The Vex debug configuration's producer covers the context menu.
    override fun prepareConfiguration(configuration: RunConfiguration, file: VirtualFile, project: Project): Boolean = false

    companion object {
        /// The id of the `debugAdapterServer` extension.
        const val SERVER_ID = "vex"
    }
}

/// One debug session of `vex dap`.
class VexDebugAdapterDescriptor(
    options: RunConfigurationOptions,
    environment: ExecutionEnvironment,
    serverDefinition: DebugAdapterServerDefinition?,
) : DebugAdapterDescriptor(options, environment, serverDefinition) {

    override fun startServer(): ProcessHandler {
        val line = GeneralCommandLine(Vex.executable(), "dap").withCharset(Charsets.UTF_8)
        environment.project.basePath?.let { line.withWorkDirectory(it) }
        return startServer(line)
    }

    // The client talks to `vex dap` over its standard input and output as soon as it starts.
    override fun getServerReadyConfig(debugMode: DebugMode): ServerReadyConfig = ServerReadyConfig(0)

    override fun getDapParameters(): Map<String, Any> {
        val file = (options as? FileOptionConfigurable)?.file?.takeIf { it.isNotBlank() }
            ?: throw IllegalStateException("Choose a .vx file or project folder to debug.")
        val path = Paths.get(file)
        val program = if (Files.isDirectory(path)) path else Vex.runTarget(path)
        val cwd = (options as? WorkingDirectoryConfigurable)?.workingDirectory?.takeIf { it.isNotBlank() }
            ?: Vex.workingDirectory(program).toString()
        val parameters = linkedMapOf<String, Any>(
            "type" to "vex",
            "request" to "launch",
            "name" to "Debug Vex program",
            "program" to program.toString(),
            "cwd" to cwd,
        )
        (options as? VexDebugConfigurationOptions)?.let {
            parameters["args"] = ParametersListUtil.parse(it.programArgs ?: "")
            parameters["stopOnEntry"] = it.stopOnEntry
        }
        (options as? EnvironmentVariablesDataConfigurable)?.envData?.envs?.takeIf { it.isNotEmpty() }?.let {
            parameters["env"] = it
        }
        return parameters
    }

    override fun getFileType(): FileType? = null

    override fun isDebuggableFile(file: VirtualFile, project: Project): Boolean = Vex.isVexFile(file)
}
