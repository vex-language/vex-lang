package org.vexlang.jetbrains.run

/// An event read from the output of `vex test`.
sealed interface VexTestEvent {
    /// A test that passed.
    data class Passed(val name: String) : VexTestEvent

    /// A test that failed, with the lines that explain why.
    data class Failed(val name: String, val details: List<String>) : VexTestEvent

    /// A line that belongs to no test result, such as the program's output or the summary.
    data class Text(val line: String) : VexTestEvent
}

/// Reads the output of `vex test` line by line.
///
/// A test's own output comes before its line with the mark, and the lines
/// explaining a failure come after it, indented or as a runtime error.
class VexTestOutputParser {
    private var failing: String? = null
    private val details = mutableListOf<String>()

    /// Returns the events that [line], without its line break, completes.
    fun feed(line: String): List<VexTestEvent> {
        val failing = failing
        if (failing != null && DETAIL.containsMatchIn(line) && !SUMMARY.matches(line)) {
            details += line
            return emptyList()
        }
        val events = finish()
        when {
            line.startsWith(PASS) -> events += VexTestEvent.Passed(line.substring(PASS.length))
            line.startsWith(FAIL) -> this.failing = line.substring(FAIL.length)
            else -> events += VexTestEvent.Text(line)
        }
        return events
    }

    /// Returns the failure still being read, at the end of the output.
    fun finish(): MutableList<VexTestEvent> {
        val name = failing ?: return mutableListOf()
        failing = null
        val event = VexTestEvent.Failed(name, details.toList())
        details.clear()
        return mutableListOf(event)
    }

    companion object {
        const val PASS = "✓ "
        const val FAIL = "✗ "
        private val SUMMARY = Regex("""^\d+ tests?: \d+ passed, \d+ failed$""")
        private val DETAIL = Regex("""^(\s|error:|warning:)""")

        /// Matches the first location of a failure, such as `--> main.vx:12`.
        val LOCATION = Regex("""^\s*(?:--> )?(.+?\.vx):(\d+)""")
    }
}
