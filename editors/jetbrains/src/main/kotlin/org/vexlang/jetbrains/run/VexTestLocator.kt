package org.vexlang.jetbrains.run

import com.intellij.execution.Location
import com.intellij.execution.PsiLocation
import com.intellij.openapi.fileEditor.OpenFileDescriptor
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.LocalFileSystem
import com.intellij.openapi.vfs.VfsUtilCore
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.pom.Navigatable
import com.intellij.psi.PsiElement
import com.intellij.psi.PsiManager
import com.intellij.psi.search.GlobalSearchScope
import com.intellij.execution.testframework.sm.runner.SMTestLocator
import org.vexlang.jetbrains.Vex

/// Finds the `test "name" { }` block of a test in the runner tree, so that it opens in the editor.
object VexTestLocator : SMTestLocator {
    const val PROTOCOL = "vex"
    private const val SEPARATOR = "::"

    /// Returns the location hint of the test [name] run from [target].
    fun hint(target: String, name: String): String = "$PROTOCOL://$target$SEPARATOR$name"

    override fun getLocation(protocol: String, path: String, project: Project, scope: GlobalSearchScope): List<Location<*>> {
        if (protocol != PROTOCOL) return emptyList()
        val split = path.indexOf(SEPARATOR)
        if (split < 0) return emptyList()
        val root = LocalFileSystem.getInstance().findFileByPath(path.substring(0, split)) ?: return emptyList()
        val name = path.substring(split + SEPARATOR.length)
        val files = mutableListOf<VirtualFile>()
        VfsUtilCore.iterateChildrenRecursively(root, { it.name != "build" && !it.name.startsWith(".") }) {
            if (Vex.isVexFile(it)) files += it
            true
        }
        for (file in files) {
            val text = VfsUtilCore.loadText(file)
            val offset = findTest(text, name)
            if (offset >= 0) {
                val psi = PsiManager.getInstance(project).findFile(file) ?: continue
                return listOf(OffsetLocation(project, psi, file, offset))
            }
        }
        return emptyList()
    }

    /// Returns the offset of the `test` keyword of the test [name] in [text], or -1.
    fun findTest(text: String, name: String): Int {
        for (m in TEST.findAll(text)) {
            if (unescape(m.groups[2]!!.value) == name) return m.groups[1]!!.range.last + 1
        }
        return -1
    }

    /// Returns [s] with the escapes of a Vex string literal resolved, as `vex test` prints names.
    fun unescape(s: String): String = ESCAPE.replace(s) { m ->
        val hex = m.groups[2]?.value
        if (hex != null) {
            String(Character.toChars(hex.toInt(16)))
        } else {
            when (val c = m.groups[1]!!.value) {
                "n" -> "\n"
                "t" -> "\t"
                "r" -> "\r"
                "0" -> "\u0000"
                else -> c
            }
        }
    }

    private val TEST = Regex("""(?m)^([ \t]*)test\s+"((?:[^"\\]|\\.)*)"""")
    private val ESCAPE = Regex("""\\(u\{([0-9A-Fa-f]{1,8})\}|.)""")

    /// A location in a file whose PSI has no element for the test, such as a TextMate file.
    private class OffsetLocation(
        project: Project,
        element: PsiElement,
        private val file: VirtualFile,
        private val offset: Int,
    ) : PsiLocation<PsiElement>(project, element) {
        override fun getVirtualFile(): VirtualFile = file
        override fun getOpenFileDescriptor(): OpenFileDescriptor = OpenFileDescriptor(project, file, offset)
        override fun getNavigatable(): Navigatable = openFileDescriptor
    }
}
