package org.vexlang.jetbrains.run

import com.intellij.execution.actions.ConfigurationContext
import com.intellij.execution.actions.LazyRunConfigurationProducer
import com.intellij.execution.configurations.ConfigurationFactory
import com.intellij.openapi.util.Ref
import com.intellij.openapi.vfs.VfsUtilCore
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.psi.PsiElement
import org.vexlang.jetbrains.Vex
import org.vexlang.jetbrains.dap.VexDebugConfiguration
import org.vexlang.jetbrains.dap.VexDebugConfigurationType
import java.nio.file.Path

/// Returns the `.vx` file, or the folder with a `package.toml`, that the context points at.
internal fun contextTarget(context: ConfigurationContext): VirtualFile? {
    val file = context.location?.virtualFile ?: return null
    if (Vex.isVexFile(file)) return file
    if (file.isDirectory && file.findChild("package.toml") != null) return file
    return null
}

/// Returns what a command run from [file] gets: its project folder, or the file itself.
internal fun targetPath(file: VirtualFile): Path {
    val path = file.toNioPath()
    return if (file.isDirectory) path else Vex.runTarget(path)
}

private val MAIN = Regex("""(?m)^\s*(?:async\s+)?fn\s+main\s*\(""")
private val TEST = Regex("""(?m)^\s*test\s+"""")

private fun hasMatch(file: VirtualFile, pattern: Regex): Boolean =
    file.isDirectory || pattern.containsMatchIn(VfsUtilCore.loadText(file))

/// Creates a configuration that runs the file's program with `vex run`.
class VexRunConfigurationProducer : LazyRunConfigurationProducer<VexRunConfiguration>() {
    override fun getConfigurationFactory(): ConfigurationFactory = VexConfigurationType.getInstance().factory

    override fun setupConfigurationFromContext(
        configuration: VexRunConfiguration,
        context: ConfigurationContext,
        sourceElement: Ref<PsiElement>,
    ): Boolean {
        val file = contextTarget(context) ?: return false
        if (!hasMatch(file, MAIN)) return false
        configuration.command = VexCommand.RUN
        configuration.target = targetPath(file).toString()
        configuration.setGeneratedName()
        return true
    }

    override fun isConfigurationFromContext(configuration: VexRunConfiguration, context: ConfigurationContext): Boolean {
        val file = contextTarget(context) ?: return false
        return configuration.command == VexCommand.RUN && configuration.target == targetPath(file).toString()
    }
}

/// Creates a configuration that runs the tests of the file, or of the project folder, with `vex test`.
class VexTestConfigurationProducer : LazyRunConfigurationProducer<VexRunConfiguration>() {
    override fun getConfigurationFactory(): ConfigurationFactory = VexConfigurationType.getInstance().factory

    override fun setupConfigurationFromContext(
        configuration: VexRunConfiguration,
        context: ConfigurationContext,
        sourceElement: Ref<PsiElement>,
    ): Boolean {
        val file = contextTarget(context) ?: return false
        if (!hasMatch(file, TEST)) return false
        configuration.command = VexCommand.TEST
        configuration.target = file.toNioPath().toString()
        configuration.setGeneratedName()
        return true
    }

    override fun isConfigurationFromContext(configuration: VexRunConfiguration, context: ConfigurationContext): Boolean {
        val file = contextTarget(context) ?: return false
        return configuration.command == VexCommand.TEST && configuration.target == file.toNioPath().toString()
    }
}

/// Creates a configuration that debugs the file's program with `vex dap`.
class VexDebugConfigurationProducer : LazyRunConfigurationProducer<VexDebugConfiguration>() {
    override fun getConfigurationFactory(): ConfigurationFactory = VexDebugConfigurationType.getInstance().factory

    override fun setupConfigurationFromContext(
        configuration: VexDebugConfiguration,
        context: ConfigurationContext,
        sourceElement: Ref<PsiElement>,
    ): Boolean {
        val file = contextTarget(context) ?: return false
        if (!hasMatch(file, MAIN)) return false
        configuration.options.file = targetPath(file).toString()
        configuration.name = "Debug ${targetPath(file).fileName}"
        return true
    }

    override fun isConfigurationFromContext(configuration: VexDebugConfiguration, context: ConfigurationContext): Boolean {
        val file = contextTarget(context) ?: return false
        return configuration.options.file == targetPath(file).toString()
    }
}
