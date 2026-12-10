import org.jetbrains.intellij.platform.gradle.IntelliJPlatformType
import org.jetbrains.intellij.platform.gradle.TestFrameworkType
import org.jetbrains.intellij.platform.gradle.tasks.PrepareSandboxTask

plugins {
    id("org.jetbrains.kotlin.jvm") version "2.4.21"
    id("org.jetbrains.intellij.platform") version "2.20.1"
}

group = "org.vexlang"
version = providers.gradleProperty("pluginVersion").get()

kotlin {
    jvmToolchain(21)
}

repositories {
    mavenCentral()
    intellijPlatform {
        defaultRepositories()
    }
}

dependencies {
    intellijPlatform {
        intellijIdeaCommunity(providers.gradleProperty("platformVersion"))
        bundledPlugin("org.jetbrains.plugins.textmate")
        plugin("com.redhat.devtools.lsp4ij", providers.gradleProperty("lsp4ijVersion").get())
        testFramework(TestFrameworkType.Platform)
        pluginVerifier(providers.gradleProperty("pluginVerifierVersion"))
    }
    testImplementation("junit:junit:4.13.2")
}

intellijPlatform {
    buildSearchableOptions = false
    pluginConfiguration {
        version = providers.gradleProperty("pluginVersion")
        ideaVersion {
            sinceBuild = providers.gradleProperty("sinceBuild")
            untilBuild = provider { null }
        }
    }
    pluginVerification {
        ides {
            create(IntelliJPlatformType.IntellijIdeaCommunity, providers.gradleProperty("platformVersion"))
        }
    }
}

// The VS Code extension owns the grammar and the shared snippets; the plugin
// is built from the same files so that both editors stay in step.
val editors = layout.projectDirectory.dir("..")
val generatedResources = layout.buildDirectory.dir("generated/resources")

val liveTemplates by tasks.registering(LiveTemplatesTask::class) {
    snippets = editors.file("snippets/vex.json")
    output = generatedResources.map { it.file("liveTemplates/Vex.xml") }
}

val textMateBundle by tasks.registering(Sync::class) {
    from(editors.file("vscode/syntaxes/vex.tmLanguage.json")) { into("syntaxes") }
    from(editors.file("vscode/language-configuration.json"))
    from(layout.projectDirectory.file("textmate/package.json"))
    into(layout.buildDirectory.dir("textmate/vex"))
}

sourceSets.main {
    resources.srcDir(liveTemplates.map { generatedResources.get() })
}

// The TextMate plugin reads bundles from folders, so the bundle ships next to
// the plugin's lib folder, in the plugin and in the test sandbox.
tasks.withType<PrepareSandboxTask>().configureEach {
    from(textMateBundle) { into(pluginName.map { "$it/textmate/vex" }) }
}

tasks.test {
    systemProperty("vex.snippets", editors.file("snippets/vex.json").asFile.path)
}

/// Converts the shared snippets in `editors/snippets/vex.json` into a live template set.
abstract class LiveTemplatesTask : DefaultTask() {
    @get:InputFile
    @get:PathSensitive(PathSensitivity.NONE)
    abstract val snippets: RegularFileProperty

    @get:OutputFile
    abstract val output: RegularFileProperty

    @TaskAction
    fun generate() {
        @Suppress("UNCHECKED_CAST")
        val all = groovy.json.JsonSlurper().parse(snippets.get().asFile) as Map<String, Map<String, Any>>
        val xml = StringBuilder("<templateSet group=\"Vex\">\n")
        for (snippet in all.values) {
            val prefix = snippet["prefix"] as String
            val description = snippet["description"] as String
            @Suppress("UNCHECKED_CAST")
            val body = (snippet["body"] as List<String>).joinToString("\n")
            val template = convert(body)
            xml.append("  <template name=\"${attr(prefix)}\" value=\"${attr(template.text)}\" ")
                .append("description=\"${attr(description)}\" toReformat=\"false\" toShortenFQNames=\"false\">\n")
            for ((variable, default) in template.variables) {
                val expression = if (default.isEmpty()) "" else "\"" + default.replace("\\", "\\\\").replace("\"", "\\\"") + "\""
                xml.append("    <variable name=\"$variable\" expression=\"\" defaultValue=\"${attr(expression)}\" alwaysStopAt=\"true\" />\n")
            }
            xml.append("    <context>\n      <option name=\"VEX\" value=\"true\" />\n    </context>\n  </template>\n")
        }
        xml.append("</templateSet>\n")
        output.get().asFile.apply { parentFile.mkdirs() }.writeText(xml.toString())
    }

    private class Template(val text: String, val variables: List<Pair<String, String>>)

    /// Turns a snippet body into live template text: `${1:text}` becomes a
    /// variable whose default is the text, `$0` becomes `$END$`, tabs become
    /// four spaces and a literal `$` becomes `$$`.
    private fun convert(body: String): Template {
        val out = StringBuilder()
        val stops = sortedMapOf<Int, Pair<String, String>>()
        val stop = Regex("""\$(\d+)|\$\{(\d+)(?::((?:\\.|[^\\}])*))?\}""")
        var i = 0
        while (i < body.length) {
            val c = body[i]
            val m = if (c == '$') stop.matchAt(body, i) else null
            when {
                c == '\\' && i + 1 < body.length -> {
                    out.append(if (body[i + 1] == '$') "$$" else body[i + 1].toString())
                    i += 2
                    continue
                }
                m != null -> {
                    val n = (m.groups[1] ?: m.groups[2])!!.value.toInt()
                    val default = m.groups[3]?.value?.replace(Regex("""\\(.)"""), "$1") ?: ""
                    if (n == 0) {
                        out.append("\$END\$")
                    } else {
                        val known = stops[n]
                        val variable = known?.first ?: (variableName(default) + n)
                        if (known == null || known.second.isEmpty()) stops[n] = variable to default
                        out.append("\$").append(variable).append("\$")
                    }
                    i += m.value.length
                    continue
                }
                c == '$' -> out.append("$$")
                c == '\t' -> out.append("    ")
                else -> out.append(c)
            }
            i++
        }
        return Template(out.toString(), stops.values.toList())
    }

    private fun variableName(default: String): String {
        val word = default.uppercase().replace(Regex("[^A-Z0-9]+"), "_").trim('_')
        return if (word.isEmpty() || word[0].isDigit()) "TAB" else word
    }

    private fun attr(s: String): String = s
        .replace("&", "&amp;").replace("\"", "&quot;").replace("<", "&lt;").replace(">", "&gt;")
        .replace("\n", "&#10;")
}
