package org.vexlang.jetbrains.run

import com.intellij.testFramework.fixtures.BasePlatformTestCase
import java.nio.file.Files

class VexRunConfigurationTest : BasePlatformTestCase() {
    private fun configuration(): VexRunConfiguration =
        VexConfigurationType.getInstance().factory.createTemplateConfiguration(project) as VexRunConfiguration

    fun testRunCommandLine() {
        val dir = Files.createTempDirectory("vex-run")
        val main = Files.writeString(dir.resolve("main.vx"), "fn main() {}\n")
        val config = configuration()
        config.target = main.toString()
        config.vexArgs = "--debug"
        config.programArgs = "a \"b c\""
        val line = config.commandLine()
        assertEquals(listOf("run", "--debug", main.toString(), "--", "a", "b c"), line.parametersList.list)
        assertEquals(dir.toRealPath(), line.workDirectory.toPath().toRealPath())
        assertEquals("main.vx", config.suggestedName())
    }

    fun testTestCommandRunsInProjectFolder() {
        val dir = Files.createTempDirectory("vex-test")
        Files.writeString(dir.resolve("package.toml"), "name = \"app\"\n")
        val src = Files.createDirectories(dir.resolve("src"))
        val file = Files.writeString(src.resolve("math.vx"), "test \"adds\" {}\n")
        val config = configuration()
        config.command = VexCommand.TEST
        config.target = file.toString()
        config.programArgs = "ignored"
        val line = config.commandLine()
        assertEquals(listOf("test", file.toString()), line.parametersList.list)
        assertEquals(dir.toRealPath(), line.workDirectory.toPath().toRealPath())
        assertEquals("Tests in math.vx", config.suggestedName())
    }
}
