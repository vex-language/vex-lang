# Write and run tests

```vex
test "adds two numbers" {
    expect(add(2, 3) == 5)
}
```

Every `test` block appears in the **Testing** view and gets a **Run Test** link above it. A failure shows the values on both sides of the comparison, at the line that failed.

**Vex: Run Tests in Project** runs them all in the terminal.
