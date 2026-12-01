package org.vexlang.jetbrains.run

import junit.framework.TestCase

class VexTestOutputTest : TestCase() {
    private fun parse(output: String): List<VexTestEvent> {
        val parser = VexTestOutputParser()
        return output.lines().flatMap { parser.feed(it) } + parser.finish()
    }

    fun testPassAndFail() {
        val events = parse(
            """
            hello
            ✓ adds
            ✗ subtracts
              expected 1, got 2
              --> math.vx:7:5
            2 tests: 1 passed, 1 failed
            """.trimIndent(),
        )
        assertEquals(
            listOf(
                VexTestEvent.Text("hello"),
                VexTestEvent.Passed("adds"),
                VexTestEvent.Failed("subtracts", listOf("  expected 1, got 2", "  --> math.vx:7:5")),
                VexTestEvent.Text("2 tests: 1 passed, 1 failed"),
            ),
            events,
        )
    }

    fun testFailureAtEndOfOutput() {
        assertEquals(listOf(VexTestEvent.Failed("last", listOf("error: index out of range"))), parse("✗ last\nerror: index out of range"))
    }

    fun testServiceMessageEscapes() {
        assertEquals("##teamcity[testStarted name='a |'b|' |[c|]|n||']\n", serviceMessage("testStarted", "name" to "a 'b' [c]\n|"))
    }

    fun testFindTest() {
        val text = "fn main() {}\n\ntest \"adds \\\"two\\\"\" {\n}\n    test \"x\" {}\n"
        assertEquals(text.indexOf("test \"adds"), VexTestLocator.findTest(text, "adds \"two\""))
        assertEquals(text.indexOf("test \"x\""), VexTestLocator.findTest(text, "x"))
        assertEquals(-1, VexTestLocator.findTest(text, "missing"))
    }

    fun testUnescape() {
        assertEquals("a\tb\u00e9\\", VexTestLocator.unescape("a\\tb\\u{e9}\\\\"))
    }

    fun testErrorLocation() {
        val m = VexErrorFilter.LOCATION.find("  --> src/main.vx:12:5")!!
        assertEquals("src/main.vx", m.groupValues[1])
        assertEquals("12", m.groupValues[2])
        assertEquals("5", m.groupValues[3])
        assertEquals("C:\\work\\a.vx", VexErrorFilter.LOCATION.find("at C:\\work\\a.vx:3")!!.groupValues[1])
    }
}
