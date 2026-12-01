package org.vexlang.jetbrains

import com.intellij.ide.FileIconProvider
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.VirtualFile
import javax.swing.Icon

/// Shows the Vex icon on `.vx` files, which the TextMate plugin would show as plain text files.
class VexFileIconProvider : FileIconProvider {
    override fun getIcon(file: VirtualFile, flags: Int, project: Project?): Icon? =
        if (Vex.isVexFile(file)) Vex.icon else null
}
