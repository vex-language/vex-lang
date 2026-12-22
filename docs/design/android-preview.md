# The Android preview

Android support is a preview. arm64 (`arm64-v8a`) is device-tested; armv7 (`armeabi-v7a`) and x64 (`x86_64`) are build-tested: built and linked, not run on a device. The label stays until every criterion below is met with recorded evidence.

## Proven today

- **CI builds, arm64.** Every example and `tests/run` program is built and linked for `android-arm64`, with OpenSSL (`TestAndroidBuilds`).
- **CI builds, all three ABIs.** A small shared library is built for arm64, armv7 and x64, as debug, release and API 29 builds, and its ELF file is checked (`TestAndroidSharedLibraries`).
- **Release smoke test, all three ABIs.** `tools/sdk/test.sh` builds a `vex:crypto` and a `vex:http` library for each Android target on the hosts that have an NDK; hosts without one skip these builds. It passed on the Windows and macOS hosts of a release dry run on 2026-12-10.
- **Phone, arm64.** HTTPS with certificate checking, a refused hostname mismatch and a refused TLS 1.0 server, in test programs and in an app.

TLS on Android is on the main branch and ships in the release after 0.3.1.

## Required to remove the label

| # | Criterion | State |
|---|---|---|
| 1 | arm64 on a phone, in one recorded run: the full `tests/run` suite for Android, `vex:net` TLS (including a bad certificate and a hostname mismatch), `vex:crypto`, `vex:sqlite`, the `process-throws` check and a smoke test of an app that doesn't use Vex UI | Not met: no passing run of the full suite is recorded |
| 2 | armv7 on the phone: if its `ro.product.cpu.abilist` includes `armeabi-v7a`, the run of criterion 1 as a 32-bit build; otherwise criterion 3 covers armv7 | Not met: the ABI list hasn't been checked |
| 3 | armv7 and x64 in CI: every `tests/run` program and the TLS test build and link for each ABI, and `readelf` checks show that no binary links the stub built without TLS and that each needs only the NDK's system libraries | Not met: CI builds only the small library for these ABIs |
| 4 | The release smoke test builds all three ABIs | Passed in the dry run above; to be confirmed on the release that removes the label |
| 5 | No open flaky failure on the Android CI jobs across five consecutive green runs of the main branch | Not yet confirmed |

When all five are met, the label is removed, and the documentation still names arm64 as device-tested and armv7 and x64 as build-tested unless a device run covers them.
