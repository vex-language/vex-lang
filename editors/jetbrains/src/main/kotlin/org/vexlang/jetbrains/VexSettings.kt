package org.vexlang.jetbrains

import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.components.PersistentStateComponent
import com.intellij.openapi.components.Service
import com.intellij.openapi.components.State
import com.intellij.openapi.components.Storage
import com.intellij.util.xmlb.XmlSerializerUtil

/// The plugin's settings, shared by every project.
@Service(Service.Level.APP)
@State(name = "VexSettings", storages = [Storage("vex.xml")])
class VexSettings : PersistentStateComponent<VexSettings> {
    /// The `vex` executable; empty to look `vex` up on the PATH.
    var vexPath: String = ""

    /// Whether the language server, `vex lsp`, starts for `.vx` files.
    var serverEnabled: Boolean = true

    override fun getState(): VexSettings = this

    override fun loadState(state: VexSettings) {
        XmlSerializerUtil.copyBean(state, this)
    }

    companion object {
        /// Returns the application's settings.
        fun getInstance(): VexSettings = ApplicationManager.getApplication().getService(VexSettings::class.java)
    }
}
