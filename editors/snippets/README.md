# Vex snippets

`vex.json` holds the snippets shared by the editor plugins. Each entry maps a name to:

- `prefix`: what the user types, in lowercase letters and digits, unique across the file.
- `description`: a short phrase shown next to the prefix.
- `body`: the lines to insert, indented with tabs, which editors turn into their own indentation.

Bodies use only three kinds of tab stop, so that every editor can convert them:

- `$1`, `$2` ... and `${1}`: tab stops, visited in order.
- `${1:text}`: a tab stop with default text, which holds no other tab stop.
- `$0`: where the cursor ends.

VS Code reads this format as it is. For JetBrains live templates, a tab stop becomes a variable such as `$NAME1$` whose default value is the text, and `$0` becomes `$END$`.

`npm run test:snippets` in `editors/vscode` checks the file.
