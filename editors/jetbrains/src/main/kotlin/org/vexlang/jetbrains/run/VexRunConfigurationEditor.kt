package org.vexlang.jetbrains.run

import com.intellij.execution.configuration.EnvironmentVariablesComponent
import com.intellij.openapi.fileChooser.FileChooserDescriptor
import com.intellij.openapi.fileChooser.FileChooserDescriptorFactory
import com.intellij.openapi.options.SettingsEditor
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.ComboBox
import com.intellij.openapi.ui.TextFieldWithBrowseButton
import com.intellij.ui.RawCommandLineEditor
import com.intellij.util.ui.FormBuilder
import javax.swing.JComponent

/// The form that edits a [VexRunConfiguration].
class VexRunConfigurationEditor(project: Project) : SettingsEditor<VexRunConfiguration>() {
    private val command = ComboBox(VexCommand.entries.toTypedArray())
    private val target = TextFieldWithBrowseButton().apply {
        val descriptor = FileChooserDescriptor(true, true, false, false, false, false)
            .withFileFilter { it.isDirectory || it.extension == "vx" }
            .withTitle("Vex File or Project Folder")
        addBrowseFolderListener(project, descriptor)
    }
    private val vexArgs = RawCommandLineEditor()
    private val programArgs = RawCommandLineEditor()
    private val workingDirectory = TextFieldWithBrowseButton().apply {
        addBrowseFolderListener(project, FileChooserDescriptorFactory.createSingleFolderDescriptor().withTitle("Working Directory"))
    }
    private val env = EnvironmentVariablesComponent()

    init {
        command.addActionListener { programArgs.isEnabled = command.selectedItem == VexCommand.RUN }
    }

    override fun resetEditorFrom(config: VexRunConfiguration) {
        command.selectedItem = config.command
        target.text = config.target
        vexArgs.text = config.vexArgs
        programArgs.text = config.programArgs
        programArgs.isEnabled = config.command == VexCommand.RUN
        workingDirectory.text = config.workingDirectory
        env.envData = config.env
    }

    override fun applyEditorTo(config: VexRunConfiguration) {
        config.command = command.selectedItem as VexCommand
        config.target = target.text.trim()
        config.vexArgs = vexArgs.text
        config.programArgs = programArgs.text
        config.workingDirectory = workingDirectory.text.trim()
        config.env = env.envData
    }

    override fun createEditor(): JComponent = FormBuilder.createFormBuilder()
        .addLabeledComponent("Command:", command)
        .addLabeledComponent("File or folder:", target)
        .addLabeledComponent("Vex flags:", vexArgs)
        .addTooltip("Before the program, e.g. --debug, --sanitize=address or -filter name.")
        .addLabeledComponent("Program arguments:", programArgs)
        .addLabeledComponent("Working directory:", workingDirectory)
        .addTooltip("Empty for the project folder (with package.toml) or the file's folder.")
        .addComponent(env)
        .panel
}
