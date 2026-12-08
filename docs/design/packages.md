# Packages

A Vex package is a public git repository with version tags. There is no upload step and no central storage: `vex get` downloads straight from the repository, and a website lists the packages it knows about.

Code imports a package by its name, and the project file says where that name comes from, as in Dart and Flutter. Moving a repository only changes one line in the project file, never the imports.

## Imports

| Form | Imports | Example |
|---|---|---|
| `vex:name` | The standard library, built in; no download and no project file entry | `import "vex:math"` |
| `package:name` | A package listed in the project file | `import "package:ui"` |
| `package:name/folder` | A folder inside a package | `import "package:charts/line"` |
| `"folder"` | A folder of the current project, relative to the importing file | `import "models"` |

```swift
import "vex:math"
import "package:ui"
import "models"

fn main() {
    println(math.max(2, 3))
    let u = models.User(name: "Ann")
}
```

A folder is one module: all `.vx` files in it share their names and use each other without imports. Code in another module that imports it uses its names alone, as in `max` or `User`, or through the module, as in `math.max` or `models.User`, and only names marked `pub` are visible there. See [Modules](../SYNTAX.md#modules).

## Using a package

```sh
vex get https://github.com/ann/charts           # the newest tag
vex get https://github.com/ann/charts@0.3.1     # a tagged version
```

`vex get` adds the dependency to `package.toml` under the package's name and records its exact hash in `package.lock`. `vex run` and `vex build` fetch whatever is missing, so a fresh clone builds with no extra step.

## Files

| File | Written by | Purpose |
|---|---|---|
| `package.toml` | The developer, and `vex get` | Package name, Vex version, dependencies |
| `package.lock` | `vex get`, never by hand | Exact version and content hash of every dependency, including indirect ones |

```toml
[package]
name = "myapp"
vex = ">=0.2.0"

[dependencies]
ui = { git = "https://github.com/vex-lang/ui", version = "0.3" }
camera = { git = "https://github.com/vex-lang/packages", path = "camera", version = "0.2" }
charts = { git = "https://github.com/ann/charts", version = "0.3.1" }
```

- The key is the name used in `import "package:..."`. It is usually the package's own name from its `package.toml`, and can be changed to resolve a clash between two packages with the same name.
- `path` names a folder inside the repository, for repositories that hold several packages.
- The name `package.toml` matches the `package:` imports and the `[package]` section, the way Flutter's `pubspec.yaml` is named after its package tool. `pub.toml` was left out because `pub` is a keyword, and `spec.toml` because it doesn't say what it describes.
- TOML was chosen because it is simple, allows comments and has no indentation rules. YAML (as in `pubspec.yaml`) was left out for its indentation mistakes and surprising values (`no` becomes false), and JSON because it allows no comments.

The lock file is committed, so a build that works today builds identically later, and a dependency whose content changed under the same tag is rejected.

Downloads go into one shared, read-only cache, `vex/pkg/<repository>@<version>` in the system's cache folder, not a folder inside each project.

## Publishing a package

1. Put the code in a public git repository with a `package.toml` at the root (or at its `path`).
2. Tag a release: `git tag v0.3.1 && git push --tags`. For a repository with several packages, tags carry the folder: `camera/v0.2.0`.

Versions follow semantic versioning: `v1.4.2` is major.minor.patch, and a new major version may break code that uses the package.

## Official packages

Where a package made by the Vex project lives depends on what it needs:

| Kind | Where | Imported as |
|---|---|---|
| Useful to every program, needs no phone | Standard library, inside `vex-lang` | `vex:http`, `vex:json`, `vex:fs`, `vex:time`, `vex:math`, `vex:strings` |
| Draws on screen | `vex-ui` | `package:ui` |
| Needs native iOS or Android code | `vex-packages`, one repo with a folder per package | `package:camera`, `package:image_picker`, `package:location`, `package:storage`, `package:notifications`, `package:maps` |

Official repositories live in a GitHub organisation rather than a personal account. `vex new` writes their entries into `package.toml`, and the website lists them first.

## Choosing versions

When two packages need different versions of a third, Vex picks the lowest version that satisfies all of them (minimal version selection, as in Go). A build never picks up a newer release by itself; versions change only when someone runs `vex get`. A build holds one version of each package, so packages that need different major versions of the same dependency can't be used together, as in Dart.

## The website

A searchable package index. It stores no code.

- **Listing.** A package appears when someone submits its repository, when `vex get` fetches it for the first time, or when its repository has the `vex` topic on GitHub.
- **Pages.** README, versions, licence, dependencies and the packages that use it, the `package.toml` line to copy, plus API docs generated from `///` comments by `vex doc`.
- **Scores.** Whether it compiles with the current Vex, has docs and tests, which platforms it supports (iOS, Android, desktop), and how widely it is used.

If the website is down, `vex get` still works, because it talks to git directly.

## Cache and checksum log

- **Cache.** Each version is downloaded once into a shared, read-only cache that parallel builds can use at once, and a project whose packages are cached builds offline.
- **Checksum log.** A public, append-only record of every version's hash, so nobody can quietly replace the code behind an existing tag. `vex get` checks each version new to `package.lock` against it; builds never ask it.

Both are described in [checksum log](checksum-log.md) (V-607). A server that keeps a copy of every published version, so an app still builds if the author deletes the repository, may come later.

## Implementation notes (V-121)

Built as described above, with these choices where the design left room:

- **Requirements.** `version` in `package.toml` is the oldest version accepted, and may be partial: `"0.3"` means 0.3.0 or newer. Only the major version must match, as in Go, so a package asking for `0.3` accepts `0.4.0` when another package needs it.
- **Selection.** Each requirement picks the oldest tag that meets it; a full `x.y.z` is taken as it is, without asking the repository. Requirements from every version visited are kept, and the highest wins, as in Go's minimal version selection.
- **`vex get` arguments.** Without a version, the newest tag; with `@0.3`, the newest 0.3.x; with `@0.3.1`, that tag. `package.toml` then gets the exact version. `--path folder` picks a folder of a repository that holds several packages. `vex get` with no arguments downloads and locks what `package.toml` lists.
- **Lock file.** TOML, one `[[package]]` table per package with its own `name`, `git`, `path` when set, `version`, `commit` and `hash`. Only the project's lock file is used; those of packages are ignored, as in Go and Dart.
- **Hash.** `sha256:` and the SHA-256 of a list of each file's SHA-256 and path, sorted by path, over the package folder without git's own files and symbolic links. Every build checks it. See [checksum log](checksum-log.md#the-hash).
- **Cache.** `<repository>[/<path>]@<version>` in the cache folder, where the repository has no scheme (`github.com/ann/charts`) and local repositories go under `local/`; `VEX_CACHE` names another folder. V-607 moved it from `~/.vex/pkg` to the system's cache folder and made it read-only; see [checksum log](checksum-log.md#the-package-cache).
- **Git.** The system `git` fetches tags with a shallow clone; since V-607 the files are read from git's objects rather than a checkout. Besides URLs it takes `file://` URLs and local paths, which are resolved from the project folder, so tests run offline.

- **C code (V-614).** A package's `[c]` section, and the section for the target, are built into every program that imports the package, from git, the cache or a path, with paths relative to the package's folder. Each `.c` and `.m` source is compiled on its own with the package's flags only, into an object in the build cache named after the package and the file and keyed by a hash of the source, every header (`.h`, `.inc`) in the package's folder, the flags, the build mode, the compiler and the target, so two packages' `util.c` never meet and a later build or another project reuses the object. Built `.o` files are linked as they are, and `.a` files after the program's own sources. The package's `-I`, `-D`, `-U` and `-L` flags also reach the program's generated C, which includes the package's `headers`; its `libs` and `frameworks` are linked. A package listed but never imported adds no C.
- **Bound files of packages.** `bind` entries of every package are checked before each build. A path package's files are written into its folder, as the project's are. A package from the cache is read-only and its hash is checked on every build, so a file it lacks or has out of date (its author didn't commit it, or the flags differ on this system) is generated into the build cache as `bind-<hash>-<name>.vx` and read in place of the package's file; authors should commit bound files so most builds need neither clang's syntax tree nor the cache.

- **`lib/` layout and exports (V-623).** A project whose top folder has no `.vx` files besides `_test.vx` ones and has a `lib/` folder keeps its root module there: `lib/*.vx` is `package:name` and `lib/<dir>` is `package:name/<dir>`, as in Dart; folder imports stay inside `lib/`. Modules under `lib/src/` can only be imported by modules of the same package; `package:name/src/...` from elsewhere is an error naming the package. `export "src/core"` adds the `pub` names of a module to the exporting one, optionally narrowed with `show` or `hide`; the checker copies the entries of its name tables, so a name reached through several paths is one declaration, and clashes are reported at the `export`. See [Package layout and exports](../SYNTAX.md#package-layout-and-exports).

- **Packages of the SDK (V-515).** `name = { sdk = "ui", version = "0.3" }` names a package that an extension installed into the SDK provides in its `[packages]` table. It is read from the extension's folder like the standard library, with no download, hash or checksum log lookup, and `package.lock` records only its `name` and `sdk`. `version`, optional, is the oldest extension release accepted. See [packages of extensions](sdk.md#packages).

Not done yet: `[dev-dependencies]`.

## Order

1. V-105 modules: folders as modules, `import` of project folders and `vex:` libraries, `package.toml`. Done.
2. V-121 `vex get` and `package.lock`, fetching `package:` dependencies from git. Done; see the notes below.
3. V-122 `vex doc`, which the website reuses.
4. V-605 the website, together with the `vex-ui` repo, its first real package.
5. V-607 cache and checksum log. Done; see [checksum log](checksum-log.md).
