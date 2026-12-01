package org.vexlang.jetbrains

import com.intellij.codeInsight.template.TemplateActionContext
import com.intellij.codeInsight.template.TemplateContextType

/// The live template context of `.vx` files, where the shared Vex snippets expand.
class VexTemplateContextType : TemplateContextType("Vex") {
    override fun isInContext(context: TemplateActionContext): Boolean =
        Vex.isVexFile(context.file.originalFile.virtualFile) || context.file.name.endsWith(".${Vex.EXTENSION}")
}
