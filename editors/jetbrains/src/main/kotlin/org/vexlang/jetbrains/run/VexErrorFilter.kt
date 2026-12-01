package org.vexlang.jetbrains.run

import com.intellij.execution.filters.Filter
import com.intellij.execution.filters.OpenFileHyperlinkInfo
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.LocalFileSystem
import java.nio.file.Path

/// Turns `file.vx:line:column` locations in compiler errors, runtime errors and test failures into links.
class VexErrorFilter(private val project: Project, private val base: Path) : Filter {
    override fun applyFilter(line: String, entireLength: Int): Filter.Result? {
        val m = LOCATION.find(line) ?: return null
        val path = m.groups[1]!!
        val file = LocalFileSystem.getInstance().findFileByNioFile(base.resolve(path.value)) ?: return null
        val lineNumber = m.groups[2]!!.value.toInt() - 1
        val column = m.groups[3]?.value?.toInt()?.minus(1) ?: 0
        val start = entireLength - line.length
        return Filter.Result(
            start + path.range.first,
            start + m.range.last + 1,
            OpenFileHyperlinkInfo(project, file, lineNumber, column),
        )
    }

    companion object {
        /// Matches `path/file.vx:12` or `path/file.vx:12:5`.
        val LOCATION = Regex("""((?:[A-Za-z]:)?[^\s:"'()]*?\.vx):(\d+)(?::(\d+))?""")
    }
}
