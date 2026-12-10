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

## Native dependencies (P3.19c)

A package that wraps a native SDK, such as a maps or payments package, declares its iOS and Android code and libraries in `[native.ios]` and `[native.android]`. Any package may write them, not only apps or packages of the UI framework, and an app may write them for its own native code. vex checks the sections when it reads the project file, so `vex check`, `vex get` and every build report a mistake at its line, in the project or in a package it uses, and passes them on unchanged: `vex build --print-app-info --json` lists them for each package (below). vex builds no Swift, Kotlin or Java. The app framework's extension turns them into the app's Swift package, Gradle dependencies and manifests today, and `vex bind ios` (V-306) and `vex bind android` (V-405) will read the same keys when they land, so the keys have one home.

```toml
[package]
name = "google_maps"
version = "0.1.0"
owns = ["google_maps"]

[native.ios]
swift-packages = [
    { url = "https://github.com/googlemaps/ios-maps-sdk", version = "10.4.0", products = ["GoogleMaps"] },
]
sources = ["platform/ios/**/*.swift", "platform/ios/*.m", "platform/ios/include"]
frameworks = ["CoreLocation"]
register = "VXGoogleMapsRegister"
min-ios = "16.0"
licenses = ["platform/ios/NOTICE"]
env = { GOOGLE_MAPS_IOS_KEY = "google_maps.ios-key" }

[native.ios.info-plist]
NSLocationWhenInUseUsageDescription = "${location_usage}"

[native.ios.placeholders]
location_usage = "google_maps.location-usage"

[native.android]
dependencies = [
    { coordinate = "com.google.android.gms:play-services-maps", version = "19.2.0" },
]
sources = ["platform/android/kotlin"]
proguard = ["platform/android/proguard-rules.pro"]
register = "org.vexlang.google_maps.Registrant"
min-sdk = 23
licenses = ["platform/android/NOTICE"]

[native.android.manifest]
permissions = ["android.permission.ACCESS_FINE_LOCATION"]
features = ["android.hardware.location.gps"]

[native.android.manifest.meta-data]
"com.google.android.geo.API_KEY" = "${mapsKey}"

[native.android.placeholders]
mapsKey = "google_maps.android-key"

[native.android.env]
GOOGLE_MAPS_ANDROID_KEY = "google_maps.android-key"
```

### `[native.ios]`

| Key | Value |
|---|---|
| `swift-packages` | A list of `{ url, version, products }`: the repository URL (`https`, `http`, `ssh`, `git` or `file`), one exact version `major.minor.patch`, and the library products the code links, a non-empty list |
| `sources` | Globs of `.swift`, `.m` and `.h` files, or folders holding them, relative to the package |
| `frameworks` | System frameworks to link, without `-framework`, such as `"CoreLocation"` |
| `info-plist` | A table merged into the app's `Info.plist`; values are strings, numbers, booleans, lists or tables, and strings, also inside lists and tables, may use `${placeholder}`s |
| `placeholders` | Each `Info.plist` placeholder and where its value comes from, as on Android (below) |
| `register` | The Objective-C function, or `@_cdecl` Swift function, the app calls at launch to register the package's native views |
| `min-ios` | The oldest iOS the native code runs on, such as `"16.0"` |
| `licenses` | Notice files of the native code and the SDKs it brings, relative to the package |
| `env` | Environment variables and the keys of owned sections they replace (below) |

### `[native.android]`

| Key | Value |
|---|---|
| `dependencies` | A list of `{ coordinate, version }`: a Maven `"group:artifact"` and one exact version |
| `sources` | Globs of `.kt` and `.java` files, or folders holding them, relative to the package |
| `manifest` | `permissions` and `features`, lists of names such as `"android.permission.CAMERA"`, and `meta-data`, a table of names and values (strings, numbers or booleans) that may use `${placeholder}`s; merged into the app's `AndroidManifest.xml` |
| `placeholders` | Each manifest placeholder and where its value comes from: a key of a section the package owns, `"google_maps.android-key"`, or an environment variable, `"$MAPS_KEY"` |
| `proguard` | R8 keep rule files, relative to the package |
| `register` | The Kotlin factory class the app calls at launch, with its package |
| `min-sdk` | The oldest Android SDK level the native code runs on, a number |
| `licenses` | As for iOS |
| `env` | As for iOS |

### Rules

- **Exact versions.** Native libraries are pinned, as the package itself is in `package.lock`: `version` is one version, never a range. `^1.2.0`, `~1.2`, `>=1.0 <2.0`, Maven ranges such as `[1.0,2.0)`, dynamic versions such as `1.+` and `latest.release`, and for Swift packages anything but `major.minor.patch` are errors that say so. The extension passes them on as Swift Package Manager `exact:` and Gradle `strictly` versions, and Xcode's `Package.resolved` and Gradle's lock file pin what those bring in turn.
- **Paths stay inside the package.** Sources, licenses and keep rules are relative paths written with `/`; an absolute path, `\`, a drive letter or a `..` segment is an error. `sources` are globs as Go's `path.Match` reads them, with `**` for any depth, and a file pattern must have one of the platform's extensions; `licenses` and `proguard` name single files.
- **Names are checked.** URLs must parse with a host, coordinates must be `group:artifact` (a version written into the coordinate gets a hint to move it), `register` must be a C identifier on iOS and a dotted Kotlin class name on Android, and permission, feature, meta-data and placeholder names must be names. Every `${name}` in an `Info.plist` value must be declared in `[native.ios.placeholders]`, and every one in meta-data in `[native.android.placeholders]`. Unknown keys, sections such as `[native.web]` and a bare `[native]` are errors listing the known ones.
- **Tables two ways.** `info-plist`, `env`, `manifest`, its `meta-data`, and `placeholders` may be written inline, `env = { KEY = "section.key" }`, or as their own section, `[native.ios.env]` or `[native.ios.placeholders]`, but not both. Keys containing dots, such as meta-data names, go in quotes.
- **Configuration.** `env` maps an environment variable to a key of a section the package owns, written `"section.key"`, such as `GOOGLE_MAPS_IOS_KEY = "google_maps.ios-key"`. The app writes the key in that section of its own `package.toml`; when the variable is set it wins, so CI and local builds can use different keys without editing the file. A section the package doesn't own is an error, so `owns` lists it. Placeholders read the same keys, and so get the same precedence, or name a variable directly.
- **Per-app values.** Some values belong to the app, not the package. App Review requires app-specific permission strings such as `NSLocationWhenInUseUsageDescription`, so the package declares `NSLocationWhenInUseUsageDescription = "${location_usage}"` with `location_usage = "google_maps.location-usage"` in `[native.ios.placeholders]`, and the app writes `[google_maps]` `location-usage = "Shows shops near you"`. vex resolves no placeholder: it checks that each is declared and passes the sections through unchanged. Placeholders are resolved at build time from the app's package.toml, with env winning; unset is a build error naming the key. The extension finds the package's `placeholders` and `env` under its entry in `packages`, and the app's values under the top-level `sections`, keyed by section with the owning package.
- **Platforms.** `min-ios` and `min-sdk` say what the native code needs; `[platforms]` still says what the package's Vex code needs and is the only one vex resolves; the extension weighs the native minimums against the app's.
- `native` is a section vex reads itself, so no package can own it and no extension can claim it.

### What tools read

`vex build --print-app-info --json` adds a `packages` array: every package of the build, directly or not, sorted by name, each with its `name`, `version` (the locked one for git, the project file's for path and SDK packages), absolute `folder`, `source` (`path`, `git` or `sdk`; there is no registry yet), `owns`, `native` with the keys above as checked (tables written either way look the same), and `sections`, the other sections its own project file writes, by name:

```json
{"versionName":"1.0.0","buildNumber":1,
 "sections":{"google_maps":{"package":"google_maps","values":{"ios-key":"AIza..."}}},
 "packages":[{"name":"google_maps","version":"0.1.0","folder":"/Users/ann/Library/Caches/vex/pkg/github.com/vex-language/vex-ui/packages/google_maps@0.1.0",
   "source":"git","owns":["google_maps"],
   "native":{"ios":{"swift-packages":[{"url":"https://github.com/googlemaps/ios-maps-sdk","version":"10.4.0","products":["GoogleMaps"]}],"register":"VXGoogleMapsRegister"},
             "android":{"dependencies":[{"coordinate":"com.google.android.gms:play-services-maps","version":"19.2.0"}],"min-sdk":23}}}]}
```

The app's own values for owned sections stay under the top-level `sections`, with their owner, as before.

## Order

1. V-105 modules: folders as modules, `import` of project folders and `vex:` libraries, `package.toml`. Done.
2. V-121 `vex get` and `package.lock`, fetching `package:` dependencies from git. Done; see the notes below.
3. V-122 `vex doc`, which the website reuses.
4. V-605 the website, together with the `vex-ui` repo, its first real package.
5. V-607 cache and checksum log. Done; see [checksum log](checksum-log.md).
