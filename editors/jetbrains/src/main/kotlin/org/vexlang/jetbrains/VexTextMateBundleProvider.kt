package org.vexlang.jetbrains

import com.intellij.ide.plugins.PluginManagerCore
import com.intellij.openapi.extensions.PluginId
import org.jetbrains.plugins.textmate.api.TextMateBundleProvider
import java.nio.file.Files

/// Gives the TextMate plugin the Vex grammar, which highlights `.vx` files and sets their brackets and comments.
///
/// The bundle is the VS Code extension's grammar and language configuration,
/// copied next to the plugin's `lib` folder when the plugin is built.
class VexTextMateBundleProvider : TextMateBundleProvider {
    override fun getBundles(): List<TextMateBundleProvider.PluginBundle> {
        val plugin = PluginManagerCore.getPlugin(PluginId.getId(PLUGIN_ID)) ?: return emptyList()
        val bundle = plugin.pluginPath.resolve("textmate/vex")
        if (!Files.isDirectory(bundle)) return emptyList()
        return listOf(TextMateBundleProvider.PluginBundle("Vex", bundle))
    }

    companion object {
        const val PLUGIN_ID = "org.vexlang.jetbrains"
    }
}
