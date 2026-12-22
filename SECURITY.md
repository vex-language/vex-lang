# Security policy

## Reporting a vulnerability

Please report security problems privately, not in a public issue: open the repository's **Security** tab and choose **Report a vulnerability**. The report reaches the maintainers only. If you can't use GitHub, email security@vexlang.org instead.

Include what you found, the version or commit, the platform, and steps to reproduce it. You'll get a reply within a week, and a fix or a plan within 90 days; we'll credit you in the release notes unless you'd rather not be named.

## Supported versions

Vex is in beta and has no stable release yet. Fixes go into `main` and the next release; only the newest release is supported.

## Scope

The compiler and `vex` command, the C runtime compiled into every program, the standard library, the package tools (`vex get`, the lockfile and checksum database), the SDK archives and their install scripts, and the editor extensions in this repository. Problems in the UI framework belong to [vex-ui](https://github.com/vex-language/vex-ui), and problems in the website to [vex-website](https://github.com/vex-language/vex-website).

Memory safety bugs in the runtime or in generated code, such as a use after free, an out-of-bounds access or a data race reachable from safe Vex code, count as security problems.

## Bundled OpenSSL

The SDK bundles OpenSSL (the release pinned in `tools/sdk/build.sh`) as static libraries: on Linux for every program that imports `vex:net` or `vex:crypto`, and on Android, whose NDK has no TLS or cryptography library, in `toolchain/sysroots/android-*` for Android builds that import them. A program carries the OpenSSL it was built with, so an OpenSSL fix reaches it only when it is rebuilt with a newer SDK.

We check the [OpenSSL security advisories](https://openssl-library.org/news/vulnerabilities/) every week. An advisory rated High or Critical that affects the bundled release ships in a Vex patch release within 7 days, with the advisory named in its release notes.
