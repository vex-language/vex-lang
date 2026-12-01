package org.vexlang.jetbrains.dap

import com.intellij.execution.configuration.EnvironmentVariablesData
import com.intellij.execution.configurations.ConfigurationFactory
import com.intellij.execution.configurations.ConfigurationTypeBase
import com.intellij.execution.configurations.ConfigurationTypeUtil
import com.intellij.execution.configurations.RunConfiguration
import com.intellij.execution.configurations.RuntimeConfigurationError
import com.intellij.openapi.components.BaseState
import com.intellij.openapi.options.SettingsEditor
import com.intellij.openapi.project.Project
import com.redhat.devtools.lsp4ij.dap.DebugAdapterManager
import com.redhat.devtools.lsp4ij.dap.configurations.DAPRunConfigurationBase
import com.redhat.devtools.lsp4ij.dap.configurations.DAPRunConfigurationOptionsBase
import com.redhat.devtools.lsp4ij.dap.configurations.options.EnvironmentVariablesDataConfigurable
import com.redhat.devtools.lsp4ij.dap.configurations.options.FileOptionConfigurable
import com.redhat.devtools.lsp4ij.dap.configurations.options.WorkingDirectoryConfigurable
import com.redhat.devtools.lsp4ij.dap.definitions.DebugAdapterServerDefinition
import org.vexlang.jetbrains.Vex
import java.nio.file.Files
import java.nio.file.Paths

/// The Vex Debug run configuration type, which debugs a program with `vex dap`.
class VexDebugConfigurationType :
    ConfigurationTypeBase(ID, "Vex Debug", "Debugs a Vex program with vex dap", Vex.icon) {
    init {
        addFactory(object : ConfigurationFactory(this) {
            override fun getId(): String = ID
            override fun createTemplateConfiguration(project: Project): RunConfiguration =
                VexDebugConfiguration(project, this, "Debug Vex")
            override fun getOptionsClass(): Class<out BaseState> = VexDebugConfigurationOptions::class.java
        })
    }

    /// The only factory of this type.
    val factory: ConfigurationFactory get() = configurationFactories.single()

    companion object {
        const val ID = "VexDebugConfiguration"

        /// Returns the registered instance.
        fun getInstance(): VexDebugConfigurationType =
            ConfigurationTypeUtil.findConfigurationType(VexDebugConfigurationType::class.java)
    }
}

/// The stored fields of a [VexDebugConfiguration], which `vex dap` gets as its launch arguments.
class VexDebugConfigurationOptions :
    DAPRunConfigurationOptionsBase(),
    FileOptionConfigurable,
    WorkingDirectoryConfigurable,
    EnvironmentVariablesDataConfigurable {

    private var program by string("")
    private var cwd by string("")
    private var envs by map<String, String>()
    private var passParentEnvs by property(true)

    /// Arguments passed to the program.
    var programArgs by string("")

    /// Whether the program stops at the start of `main`.
    var stopOnEntry by property(false)

    override fun getFile(): String? = program

    override fun setFile(file: String?) {
        program = file
    }

    override fun getWorkingDirectory(): String? = cwd

    override fun setWorkingDirectory(workingDirectory: String?) {
        cwd = workingDirectory
    }

    override fun getEnvData(): EnvironmentVariablesData = EnvironmentVariablesData.create(envs, passParentEnvs)

    override fun setEnvData(envData: EnvironmentVariablesData) {
        envs = envData.envs.toMutableMap()
        passParentEnvs = envData.isPassParentEnvs
    }
}

/// A configuration that debugs a `.vx` file or project folder with `vex dap`.
class VexDebugConfiguration(project: Project, factory: ConfigurationFactory, name: String) :
    DAPRunConfigurationBase<VexDebugConfigurationOptions>(project, factory, name) {

    public override fun getOptions(): VexDebugConfigurationOptions = super.getOptions() as VexDebugConfigurationOptions

    override fun getDebugAdapterServer(): DebugAdapterServerDefinition? =
        DebugAdapterManager.getInstance().getDebugAdapterServerById(VexDebugAdapterFactory.SERVER_ID)

    override fun getConfigurationEditor(): SettingsEditor<out RunConfiguration> = VexDebugConfigurationEditor(project)

    override fun checkConfiguration() {
        val file = options.file
        if (file.isNullOrBlank()) throw RuntimeConfigurationError("Choose a .vx file or project folder.")
        if (!Files.exists(Paths.get(file))) throw RuntimeConfigurationError("$file doesn't exist.")
    }
}
