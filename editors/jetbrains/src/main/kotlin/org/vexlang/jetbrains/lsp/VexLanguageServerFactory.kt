package org.vexlang.jetbrains.lsp

import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.openapi.project.Project
import com.redhat.devtools.lsp4ij.LanguageServerEnablementSupport
import com.redhat.devtools.lsp4ij.LanguageServerFactory
import com.redhat.devtools.lsp4ij.server.OSProcessStreamConnectionProvider
import com.redhat.devtools.lsp4ij.server.StreamConnectionProvider
import org.vexlang.jetbrains.Vex
import org.vexlang.jetbrains.VexSettings

/// Starts the language server, `vex lsp`, for `.vx` files.
class VexLanguageServerFactory : LanguageServerFactory, LanguageServerEnablementSupport {
    override fun createConnectionProvider(project: Project): StreamConnectionProvider =
        VexLanguageServer(project)

    override fun isEnabled(project: Project): Boolean = VexSettings.getInstance().serverEnabled

    override fun setEnabled(enabled: Boolean, project: Project) {
        VexSettings.getInstance().serverEnabled = enabled
    }
}

/// The `vex lsp` process, which talks over standard input and output.
class VexLanguageServer(project: Project) : OSProcessStreamConnectionProvider() {
    init {
        val line = GeneralCommandLine(Vex.executable(), "lsp").withCharset(Charsets.UTF_8)
        project.basePath?.let { line.withWorkDirectory(it) }
        commandLine = line
    }
}
