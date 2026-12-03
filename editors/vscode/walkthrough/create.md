# Create a project

**Vex: New Project...** asks for a name and a folder, then runs `vex new`:

```text
myapp/
  package.toml      the package name and version
  main.vx           fn main() and a function it calls
  main_test.vx      a test of that function
  README.md
  .gitignore
```

Pick **Package** instead of **Program** for a library that other projects import with `import "package:<name>"`.
