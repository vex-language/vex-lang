package org.vexlang.jetbrains.run

import com.intellij.execution.process.ProcessOutputTypes
import com.intellij.execution.testframework.TestConsoleProperties
import com.intellij.execution.testframework.sm.runner.OutputToGeneralTestEventsConverter
import com.intellij.openapi.util.Key
import jetbrains.buildServer.messages.serviceMessages.ServiceMessageVisitor

/// Turns the `✓ name` and `✗ name` lines of `vex test` into test runner events.
class VexTestEventsConverter(
    testFrameworkName: String,
    consoleProperties: TestConsoleProperties,
    private val target: String,
) : OutputToGeneralTestEventsConverter(testFrameworkName, consoleProperties) {
    private val parser = VexTestOutputParser()
    private var visitor: ServiceMessageVisitor? = null

    override fun processServiceMessages(text: String, outputType: Key<*>, visitor: ServiceMessageVisitor): Boolean {
        this.visitor = visitor
        if (outputType == ProcessOutputTypes.SYSTEM) return super.processServiceMessages(text, outputType, visitor)
        val events = parser.feed(text.trimEnd('\n', '\r'))
        if (events.isEmpty()) return true
        for (event in events) emit(event, text, outputType, visitor)
        return true
    }

    override fun flushBufferOnProcessTermination(exitCode: Int) {
        super.flushBufferOnProcessTermination(exitCode)
        val visitor = visitor ?: return
        for (event in parser.finish()) emit(event, "", ProcessOutputTypes.STDOUT, visitor)
    }

    private fun emit(event: VexTestEvent, text: String, outputType: Key<*>, visitor: ServiceMessageVisitor) {
        when (event) {
            is VexTestEvent.Text -> {
                val line = if (text.endsWith("\n")) "${event.line}\n" else event.line
                // A line that isn't a service message is shown as it is.
                super.processServiceMessages(line, outputType, visitor)
            }
            is VexTestEvent.Passed -> {
                send("testStarted", outputType, visitor, "name" to event.name, "locationHint" to locationHint(event.name))
                send("testFinished", outputType, visitor, "name" to event.name)
            }
            is VexTestEvent.Failed -> {
                send("testStarted", outputType, visitor, "name" to event.name, "locationHint" to locationHint(event.name))
                val message = event.details.firstOrNull()?.trim() ?: "failed"
                val details = event.details.drop(1).joinToString("\n")
                send("testFailed", outputType, visitor, "name" to event.name, "message" to message, "details" to details)
                send("testFinished", outputType, visitor, "name" to event.name)
            }
        }
    }

    private fun send(name: String, outputType: Key<*>, visitor: ServiceMessageVisitor, vararg attributes: Pair<String, String>) {
        super.processServiceMessages(serviceMessage(name, *attributes), outputType, visitor)
    }

    private fun locationHint(name: String): String = VexTestLocator.hint(target, name)
}

/// Returns a test runner service message, such as `##teamcity[testStarted name='a']`, with its values escaped.
internal fun serviceMessage(name: String, vararg attributes: Pair<String, String>): String {
    val text = StringBuilder("##teamcity[").append(name)
    for ((key, value) in attributes) {
        text.append(' ').append(key).append("='")
        for (c in value) {
            when (c) {
                '|' -> text.append("||")
                '\'' -> text.append("|'")
                '\n' -> text.append("|n")
                '\r' -> text.append("|r")
                '[' -> text.append("|[")
                ']' -> text.append("|]")
                else -> text.append(c)
            }
        }
        text.append('\'')
    }
    return text.append("]\n").toString()
}
