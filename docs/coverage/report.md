# Compiler coverage

Statement coverage of the type checker, code generator, parser and lexer,
counting the unit tests and the end-to-end tests in tests/ together.
The release bar is 85% for each package. Made by tools/coverage.sh at
commit df2348b9; run it again to update this file.

| Package | Statements | Covered | Coverage |
|---|---|---|---|
| codegen | 6886 | 6527 | 94.8% |
| lexer | 480 | 473 | 98.5% |
| parser | 2294 | 2279 | 99.3% |
| types | 10397 | 9736 | 93.6% |
| all four | 20057 | 19015 | 94.8% |
