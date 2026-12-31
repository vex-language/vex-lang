# Contributing to Vex

## Before writing code

Language changes are designed before they are built. New syntax or semantics is first added to [docs/SYNTAX.md](docs/SYNTAX.md) or written up in `docs/design/`, and approved, before the compiler implements it. Open a proposal issue first if you aren't sure a change is wanted.

Work is planned in [BACKLOG.md](BACKLOG.md). Each task has an ID such as `V-124`; pull requests name the tasks they complete and tick them (`[x]`) in the same branch.

## Building

You need Go (the version in `go.mod`) and a C compiler: clang on macOS (`xcode-select --install`), clang or gcc on Linux.

```sh
./build.sh          # builds bin/vex
bin/vex doctor      # checks the tools Vex builds with
```

## Branches

- `main` always works. Nothing is committed to it directly.
- One branch per task: `feature/<name>`, `fix/<name>`, `docs/<name>` or `chore/<name>`.
- A branch that builds on another unmerged branch starts from it, and its pull request targets that branch.
- A pull request lists its backlog task IDs and the checks that ran. Changes asked for in review are new commits.
- Pull requests are merged with merge commits, never squashed or rebased.

## Commit messages

- Imperative mood, capitalized, no trailing period, at most 50 characters: `Add default type arguments`.
- A body only when the reason isn't obvious: a blank line after the subject, wrapped at 72 characters, saying why rather than what.
- One logical change per commit. No prefixes, emoji, trailers or footers.

## Checks

Run them before every pull request; CI runs the same on Linux, macOS and Windows:

```sh
gofmt -l .          # lists nothing
go vet ./...
go test ./...
```

`go test` includes the golden tests: each program in `examples/` runs and its output is compared with the `.out` file next to it. Some tests need extra tools and skip without them, such as Xcode for iOS, the Android NDK for Android and lldb for the debugger. Tests that run on the iOS Simulator also skip unless `VEX_TEST_SIMULATOR` holds the name or identifier of a simulator they may boot and use; they never create one.

Speed is the first goal of Vex. A change to code generation, the runtime or the collector that may affect speed, allocations or binary size also runs the benchmarks against their Go equivalents:

```sh
bench/run.sh
```

and the pull request shows the table before and after. See [bench/README.md](bench/README.md).

A change to the runtime, code generation or the collector also passes its tests under the sanitizers and under `VEX_GC_STRESS=1 VEX_GC_VERIFY=1`, as the sanitizers job in [.github/workflows/ci.yml](.github/workflows/ci.yml) does. A bug found by fuzzing or review gets its regression test in the same pull request: a minimized seed in `tests/testdata/fuzz/` or a case in `tests/run` or `tests/errors`.

## How a pull request merges

1. CI runs on every pull request. One check sums it up, `ci-gate`, and it is the check `main` requires. A pull request of docs only skips the heavy jobs and still gets a `ci-gate`.
2. A pull request that needs review gets `needs audit`. The reviewer answers with `audit ok` or `changes requested`. `audit ok` applies to one head commit: new commits take it away again, put back `needs audit` and turn auto-merge off.
3. Add `autosubmit` when it should merge. Once it has `audit ok` and not `do not merge`, auto-merge turns on, and GitHub merges it, with a merge commit, as soon as `ci-gate` passes. Removing `autosubmit`, or adding `do not merge`, turns auto-merge off again. When a merge starts no CI on `main`, as one made with the workflow's token doesn't, the CI on main workflow starts it on its next check, about every 15 minutes, though GitHub may run a schedule later; merges close together share that run.
4. A red from a test that is known to be flaky is never rerun until it turns green. The issue tracking that test is labelled `flaky`. A pull request held back only by it can be merged by a maintainer, by hand, with `ledger exempt` and a comment linking that issue.

Other labels sort pull requests and issues: `area: runtime`, `area: gc`, `area: compiler`, `area: ci`, `area: editors`, `platform: windows`, `platform: android`, `platform: ios`, and `P0` or `P1` for the most urgent bugs.

## Bots

- **Labeler**: labels each pull request by the paths it changes (`.github/labeler.yml`), and adds `needs audit` when it is opened. `area: gc` is added by hand.
- **Dependabot**: weekly updates of GitHub Actions, Go modules, the VS Code extension's npm packages and the JetBrains plugin's Gradle build, labelled `dependencies`: one pull request per ecosystem with all its updates, major ones included. Security updates come on their own.
- **CodeQL**: analyzes the Go code and the C runtime and standard library every week and on each pull request; results are in the Security tab.
- **Welcome**: a short note on a contributor's first issue and first pull request.
- GitHub runs `pull_request_target` workflows only when the repository's Actions policy 39311 lists them (labeler, welcome and autosubmit). A new one is added to that policy by an admin, after audit.
- Security: secret scanning blocks pushes that contain secrets, and vulnerabilities can be reported privately from the Security tab.

## Code style

- Go code is formatted with `gofmt`, Vex code with `vex fmt`.
- Doc comments are full sentences above declarations: `//` in Go and C, `///` in Vex.
- Functions start with a third-person verb (`// Returns the type of [expr].`); types and fields with a noun phrase (`// A token from the lexer.`).
- Identifiers are referenced in square brackets: `[Token]`, `[Parser.parseExpr]`.
- The first sentence is a short summary; more lines only when they say something the code doesn't. No placeholder or TODO comments.

## Tool use

Issues, pull requests and Discussions posts follow [AI_POLICY.md](AI_POLICY.md), which says which tools you may use and what to disclose.

## Joining the team

Anyone who contributes well and keeps contributing can join the team: core contributors and maintainers are invited for their work and are featured on the [team page](https://vexlang.org/team). [GOVERNANCE.md](GOVERNANCE.md) describes the roles, how invitations work and how decisions are made. Issues labelled [good first issue](https://github.com/vex-language/vex-lang/labels/good%20first%20issue) are a good place to start.

## Reporting problems

Bugs and proposals go in [issues](https://github.com/vex-language/vex-lang/issues/new/choose). Security problems are reported privately, as [SECURITY.md](SECURITY.md) describes.

Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md).
