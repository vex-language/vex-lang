package org.vexlang.jetbrains

import com.intellij.openapi.fileChooser.FileChooserDescriptorFactory
import com.intellij.openapi.options.Configurable
import com.intellij.openapi.ui.TextFieldWithBrowseButton
import com.intellij.ui.components.JBCheckBox
import com.intellij.util.ui.FormBuilder
import javax.swing.JComponent

/// The Vex page under Settings, Languages & Frameworks.
class VexConfigurable : Configurable {
    private val path = TextFieldWithBrowseButton().apply {
        addBrowseFolderListener(null, FileChooserDescriptorFactory.createSingleFileNoJarsDescriptor().withTitle("Vex Executable"))
    }
    private val server = JBCheckBox("Start the language server (vex lsp) for .vx files")

    override fun getDisplayName(): String = "Vex"

    override fun createComponent(): JComponent = FormBuilder.createFormBuilder()
        .addLabeledComponent("Vex executable:", path)
        .addTooltip("Leave empty to look vex up on the PATH.")
        .addComponent(server)
        .addComponentFillVertically(javax.swing.JPanel(), 0)
        .panel

    override fun isModified(): Boolean {
        val s = VexSettings.getInstance()
        return path.text.trim() != s.vexPath || server.isSelected != s.serverEnabled
    }

    override fun apply() {
        val s = VexSettings.getInstance()
        s.vexPath = path.text.trim()
        s.serverEnabled = server.isSelected
    }

    override fun reset() {
        val s = VexSettings.getInstance()
        path.text = s.vexPath
        server.isSelected = s.serverEnabled
    }
}
