package org.vexlang.jetbrains

import com.intellij.codeInsight.template.impl.TemplateManagerImpl
import com.intellij.codeInsight.template.impl.TemplateSettings
import com.intellij.openapi.actionSystem.IdeActions
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.testFramework.fixtures.BasePlatformTestCase
import org.jetbrains.plugins.textmate.TextMateService
import java.io.File

class VexPluginTest : BasePlatformTestCase() {
    fun testBundleHoldsTheVexGrammar() {
        val bundles = VexTextMateBundleProvider().getBundles()
        assertEquals(1, bundles.size)
        val reader = TextMateService.getInstance().readBundle(bundles[0].path)!!
        val grammars = reader.readGrammars().toList()
        assertEquals(1, grammars.size)
        assertEquals("source.vex", grammars[0].plist.value.getPlistValue("scopeName")?.string)
        assertTrue(grammars[0].fileNameMatchers.toString(), grammars[0].fileNameMatchers.any { it.toString().contains("vx") })
        assertTrue(reader.readPreferences().any())
    }

    fun testEverySharedSnippetIsALiveTemplate() {
        val source = File(System.getProperty("vex.snippets")).readText()
        val prefixes = Regex(""""prefix"\s*:\s*"([^"]+)"""").findAll(source).map { it.groupValues[1] }.toList()
        assertTrue(prefixes.isNotEmpty())
        val templates = TemplateSettings.getInstance().templates.filter { it.groupName == "Vex" }
        assertSameElements(templates.map { it.key }, prefixes)
    }

    fun testTemplateExpandsInVxFile() {
        TemplateManagerImpl.setTemplateTesting(testRootDisposable)
        myFixture.configureByText("main.vx", "fn<caret>")
        myFixture.performEditorAction(IdeActions.ACTION_EXPAND_LIVE_TEMPLATE_BY_TAB)
        myFixture.type("greet")
        val state = TemplateManagerImpl.getTemplateState(myFixture.editor)!!
        WriteCommandAction.runWriteCommandAction(project) { state.gotoEnd(false) }
        assertEquals("fn greet() {\n    \n}", myFixture.editor.document.text)
    }

    fun testTemplateStaysOutOfOtherFiles() {
        TemplateManagerImpl.setTemplateTesting(testRootDisposable)
        myFixture.configureByText("notes.txt", "fn<caret>")
        myFixture.performEditorAction(IdeActions.ACTION_EXPAND_LIVE_TEMPLATE_BY_TAB)
        assertNull(TemplateManagerImpl.getTemplateState(myFixture.editor))
    }

    fun testDollarAndPlaceholdersConvert() {
        val struct = TemplateSettings.getInstance().getTemplate("struct", "Vex")!!
        assertEquals("struct \$NAME1\$ {\n    \$FIELD2\$: \$INT3\$\n    \$END\$\n}", struct.string)
    }
}
