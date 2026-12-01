package org.vexlang.jetbrains.dap

import com.intellij.execution.configuration.EnvironmentVariablesComponent
import com.intellij.openapi.fileChooser.FileChooserDescriptor
import com.intellij.openapi.fileChooser.FileChooserDescriptorFactory
import com.intellij.openapi.options.SettingsEditor
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.TextFieldWithBrowseButton
import com.intellij.ui.RawCommandLineEditor
import com.intellij.ui.components.JBCheckBox
import com.intellij.util.ui.FormBuilder
import javax.swing.JComponent

/// The form that edits a [VexDebugConfiguration].
class VexDebugConfigurationEditor(project: Project) : SettingsEditor<VexDebugConfiguration>() {
    private val program = TextFieldWithBrowseButton().apply {
        val descriptor = FileChooserDescriptor(true, true, false, false, false, false)
            .withFileFilter { it.isDirectory || it.extension == "vx" }
            .withTitle("Vex File or Project Folder")
        addBrowseFolderListener(project, descriptor)
    }
    private val args = RawCommandLineEditor()
    private val workingDirectory = TextFieldWithBrowseButton().apply {
        addBrowseFolderListener(project, FileChooserDescriptorFactory.createSingleFolderDescriptor().withTitle("Working Directory"))
    }
    private val env = EnvironmentVariablesComponent()
    private val stopOnEntry = JBCheckBox("Stop at the start of main")

    override fun resetEditorFrom(config: VexDebugConfiguration) {
        val options = config.options
        program.text = options.file ?: ""
        args.text = options.programArgs ?: ""
        workingDirectory.text = options.workingDirectory ?: ""
        env.envData = options.envData
        stopOnEntry.isSelected = options.stopOnEntry
    }

    override fun applyEditorTo(config: VexDebugConfiguration) {
        val options = config.options
        options.file = program.text.trim()
        options.programArgs = args.text
        options.workingDirectory = workingDirectory.text.trim()
        options.envData = env.envData
        options.stopOnEntry = stopOnEntry.isSelected
    }

    override fun createEditor(): JComponent = FormBuilder.createFormBuilder()
        .addLabeledComponent("File or folder:", program)
        .addLabeledComponent("Program arguments:", args)
        .addLabeledComponent("Working directory:", workingDirectory)
        .addTooltip("Empty for the project folder (with package.toml) or the file's folder.")
        .addComponent(env)
        .addComponent(stopOnEntry)
        .panel
}
