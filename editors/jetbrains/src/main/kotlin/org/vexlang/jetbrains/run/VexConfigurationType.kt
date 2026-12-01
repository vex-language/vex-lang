package org.vexlang.jetbrains.run

import com.intellij.execution.configurations.ConfigurationFactory
import com.intellij.execution.configurations.ConfigurationTypeBase
import com.intellij.execution.configurations.ConfigurationTypeUtil
import com.intellij.execution.configurations.RunConfiguration
import com.intellij.openapi.components.BaseState
import com.intellij.openapi.project.Project
import org.vexlang.jetbrains.Vex

/// The Vex run configuration type, which runs `vex run` or `vex test`.
class VexConfigurationType : ConfigurationTypeBase(ID, "Vex", "Runs or tests a Vex program", Vex.icon) {
    init {
        addFactory(object : ConfigurationFactory(this) {
            override fun getId(): String = ID
            override fun createTemplateConfiguration(project: Project): RunConfiguration =
                VexRunConfiguration(project, this, "Vex")
            override fun getOptionsClass(): Class<out BaseState> = VexRunConfigurationOptions::class.java
        })
    }

    /// The only factory of this type.
    val factory: ConfigurationFactory get() = configurationFactories.single()

    companion object {
        const val ID = "VexRunConfiguration"

        /// Returns the registered instance.
        fun getInstance(): VexConfigurationType = ConfigurationTypeUtil.findConfigurationType(VexConfigurationType::class.java)
    }
}
