package org.vexlang.jetbrains.run

import com.intellij.execution.DefaultExecutionResult
import com.intellij.execution.ExecutionResult
import com.intellij.execution.Executor
import com.intellij.execution.configurations.CommandLineState
import com.intellij.execution.process.ProcessHandler
import com.intellij.execution.runners.ExecutionEnvironment
import com.intellij.execution.runners.ProgramRunner
import com.intellij.execution.testframework.sm.SMCustomMessagesParsing
import com.intellij.execution.testframework.sm.SMTestRunnerConnectionUtil
import com.intellij.execution.testframework.sm.runner.SMTRunnerConsoleProperties
import com.intellij.execution.testframework.sm.runner.SMTestLocator
import com.intellij.execution.testframework.sm.runner.OutputToGeneralTestEventsConverter
import com.intellij.execution.testframework.TestConsoleProperties

/// Runs `vex test` and shows its results in the test runner tree.
class VexTestState(private val config: VexRunConfiguration, environment: ExecutionEnvironment) :
    CommandLineState(environment) {

    override fun startProcess(): ProcessHandler = startVex(config)

    override fun execute(executor: Executor, runner: ProgramRunner<*>): ExecutionResult {
        val handler = startProcess()
        val properties = VexTestConsoleProperties(config, executor)
        val console = SMTestRunnerConnectionUtil.createAndAttachConsole(FRAMEWORK, handler, properties)
        console.addMessageFilter(VexErrorFilter(config.project, config.resolvedWorkingDirectory()))
        return DefaultExecutionResult(console, handler, *createActions(console, handler, executor))
    }

    companion object {
        const val FRAMEWORK = "Vex"
    }
}

/// Connects the output of `vex test` to the test runner tree.
class VexTestConsoleProperties(private val config: VexRunConfiguration, executor: Executor) :
    SMTRunnerConsoleProperties(config, VexTestState.FRAMEWORK, executor),
    SMCustomMessagesParsing {

    init {
        isIdBasedTestTree = false
    }

    override fun getTestLocator(): SMTestLocator = VexTestLocator

    override fun createTestEventsConverter(
        testFrameworkName: String,
        consoleProperties: TestConsoleProperties,
    ): OutputToGeneralTestEventsConverter = VexTestEventsConverter(testFrameworkName, consoleProperties, config.target)
}
