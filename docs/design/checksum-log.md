# Package cache and checksum log

Packages are git tags in other people's repositories (see [packages](packages.md)). A tag can be moved, a host can be compromised, and a network path can be tampered with. Two things guard a Vex build against that:

1. **The lock file** records the content hash of every dependency. Once a project has locked a version, every later build, on every machine, gets exactly those files or stops.
2. **The checksum log** covers the moment before that: the first time anyone adds a version to a lock file. It is a public, append-only record of the hash each version had when the log first saw it, so a developer adding `charts 0.3.1` today gets the same files as everyone who added it before, or a loud error.

Both are built on a shared, read-only package cache. This page describes all three, what was built in V-607, and what the project owner has to do to run the public log.

## The package cache

| | |
|---|---|
| Where | `VEX_CACHE`, or `vex/pkg` in the system's cache folder: `~/Library/Caches/vex/pkg` on macOS, `$XDG_CACHE_HOME/vex/pkg` (`~/.cache/vex/pkg`) on Linux, `%LocalAppData%\vex\pkg` on Windows |
| Layout | `<repository>[/<folder>]@<version>/` holds the package's files, `…@<version>.info` the commit and hash recorded at download, `…@<version>.lock` the download lock; `.sumdb/<log>/latest` the newest verified tree head of each checksum log |
| Clearing | `vex clean --packages` removes every package and keeps `.sumdb` |

- **Once per version.** Each version is stored once, shared by every project, keyed by its repository without the URL scheme and its version, such as `github.com/ann/charts@0.3.1`. Local repositories go under `local/`.
- **Read-only.** Files are written with mode 0444 (0555 when git marks them executable) and folders 0555, so an editor or a build can't change a dependency by accident. Windows gets the read-only flag on files only, since it ignores the flag on folders but won't remove a folder that has it. That is why the cache is cleared with `vex clean --packages` rather than by hand.
- **Exact bytes.** The files are read from git's objects (`git ls-tree` and `git cat-file --batch` on a shallow bare clone), not from a checkout, so `core.autocrlf` and `.gitattributes` line-ending rules can't make Windows store other bytes than macOS. Symbolic links and submodules are left out. Paths that can't be files on every system stop the download: two names that differ only in case, `..`, `.git`, Windows device names such as `con`, and characters Windows forbids.
- **Safe for parallel builds.** A download holds an OS file lock on `<version>.lock` (`flock` on Unix, `LockFileEx` on Windows); others wait and then use its result. The files go into a temporary folder in the cache, which is renamed into place, and `<version>.info` is written last, also by rename. A folder without `.info`, left by a build that was stopped, is removed and downloaded again. Readers that find `.info` need no lock.
- **Offline.** A build reads only the lock file and the cache. Once a project's packages are cached it builds with no network, and a missing repository doesn't matter.
- **Checked on every build.** Each build hashes the cached folder again and compares it with the lock file, so a changed file is caught even though the cache is read-only.

## The hash

```
sha256:<hex SHA-256 of the list below>

<hex SHA-256 of file 1>  <path 1>
<hex SHA-256 of file 2>  <path 2>
…
```

One line per file, two spaces between hash and path, paths relative to the package folder with `/` between folders, sorted by byte value, each line ending in `\n`. File modes, times and empty folders aren't part of it, so the same version hashes the same on every system; executable bits differ between filesystems, and Windows has none. It is the same list Go's `dirhash` `h1:` hashes, written in hex with a `sha256:` prefix, which is what V-121 already put in lock files, so no existing lock file changes.

## Lock file checks

`package.lock` keeps `version`, `commit` and `hash` for each package. On every fetch:

- A version the lock file holds must hash to its `hash`. Otherwise the build stops, names both hashes and the folder, and says the files were changed or the tag moved, with `vex clean --packages` to download again.
- A version new to the lock file (only `vex get` adds those) must hash to what `.info` recorded at download, so a cached copy changed before it was locked is caught, and is then checked against the checksum log.

## The checksum log

The log follows the design of Go's checksum database (`sum.golang.org`), which has run since 2019: a Merkle tree as in Certificate Transparency (RFC 6962 and RFC 9162), with tree heads signed in the note format.

### Records

One record per package version, a single line:

```
github.com/ann/charts 0.3.1 sha256:7c0f…
github.com/vex-lang/packages//camera 0.2.0 sha256:91ab…
```

The key is the repository without its scheme, so `https://github.com/ann/charts` and `git@github.com:ann/charts` are one package, then `//` and the folder for a package that lives in a folder of a repository. The version is the three numbers of the tag. The commit isn't recorded: the hash is what the build depends on, and a tag recreated on another commit with the same files is harmless.

### The tree

Leaves are `SHA-256(0x00 || record)` and inner nodes `SHA-256(0x01 || left || right)`, with the RFC 6962 shape for any number of leaves. A **tree head** is the signed text

```
sum.vexlang.org
4213
pB2A0jzyBmX8p/4K2ZvGc+O2nb9yXc3cJ1VbQ0Hj6mE=
```

the log's name, the number of records, and the root hash in base64, as a **signed note**: the text, a blank line, then one line per signature, `— <name> <base64 of 4-byte key id and Ed25519 signature>`. The key id is the first four bytes of `SHA-256(name || "\n" || 0x01 || public key)`. Signatures by keys a client doesn't know are ignored, so witnesses can cosign tree heads later without breaking older clients.

Keys are written as text:

```
verifier: sum.vexlang.org+<8 hex digits of key id>+<base64 of 0x01 and the 32-byte public key>
signer:   PRIVATE+KEY+sum.vexlang.org+<key id>+<base64 of 0x01 and the 32-byte seed>
```

### Protocol

Plain HTTP GET requests, answered with text:

| Request | Answer |
|---|---|
| `/latest` | The newest signed tree head |
| `/lookup?key=K&version=V` | The record's index, a newline, the record, then the signed tree head it is in. A version the log hasn't seen is fetched from its repository and added first. A version it can't fetch is a 404. |
| `/proof/inclusion?index=I&size=N` | The hashes proving record I is in the tree of N records, one base64 hash per line |
| `/proof/consistency?old=M&new=N` | The hashes proving the tree of M records is the start of the tree of N |

Go's log serves fixed tiles of the tree instead of computed proofs, which a CDN can cache forever and which lets clients read the whole tree. Computed proofs were chosen here because the server is a page of code and its answers are as easy to check; tiles can be added beside them later without changing records, tree heads or keys.

### What the client checks

`vex get` asks the log about each version that is new to `package.lock`:

1. It checks the tree head's signature with the log's verifier key and that its first line is the log's name.
2. It checks the record is for the key and version it asked about.
3. It fetches the inclusion proof and checks the record is in that signed tree.
4. It compares the tree head with the newest one it has verified before, kept in `$VEX_CACHE/.sumdb/<log>/latest` under a file lock. A larger tree must come with a consistency proof from the kept one, and then replaces it; a smaller tree must be the start of the kept one; a tree of the same size must have the same root.
5. It compares the record's hash with the hash of what it downloaded.

A failed step 1 to 4 means the log, or the path to it, is lying, and is reported as such; in particular, two signed tree heads that can't both be true mean the log has **forked**, showing different records to different clients, and both heads are printed so they can be reported. A failed step 5 means the repository serves other code for that version than it did when the log first saw it; the download is removed from the cache and nothing is locked. Neither error has a "continue anyway".

Builds never ask the log: once a version is in `package.lock`, the lock file is the authority, so builds work offline and the log learns nothing about them.

### Settings

| Variable | Meaning |
|---|---|
| `VEX_SUMDB` | The log: its verifier key, then optionally a space and its URL (otherwise `https://<name>`). `off` turns the check off. Empty means the built-in default. |
| `VEX_PRIVATE` | Comma-separated patterns of private repositories, never sent to the log |
| `VEX_NOSUMCHECK` | Patterns of repositories that skip the log while staying otherwise public |

Patterns are globs matched against the leading path elements of the repository key: `github.com/acme` matches every repository of that account, `*.corp.example` every repository on hosts under that domain, as in Go's `GOPRIVATE`. Local repositories (paths and `file://` URLs) never go to the log. A version the log can't find comes back with a message that suggests `VEX_PRIVATE` with the repository filled in.

### Privacy

A lookup tells the log which package version is being added, though not by which project. Private repository names leak that way unless they are in `VEX_PRIVATE`, which is why the error for an unknown version points there. Because builds never ask, the log sees one request per developer per new version, not one per build.

## Status (V-607)

Built:

- The cache, its locking, the read-only layout and `vex clean --packages` (`compiler/packages/cache.go`, `compiler/filelock`).
- Lock file verification on every fetch (`compiler/packages/packages.go`).
- The note format, tree hashing, proof generation and checking, the client, and a minimal reference server that keeps its records in memory and appends them to a file (`compiler/sumdb`). Tests run it on loopback with local git repositories as packages, including tampered answers, a log signed by another key, and forked tree heads of the same, larger and smaller size.
- A command for the server and for making keys (`tools/sumdb`).

Not deployed: there is no public log yet, so the built-in default (`defaultSumDB` in `compiler/packages/sumcheck.go`) is empty, which leaves the check off unless `VEX_SUMDB` is set. The planned name is `sum.vexlang.org`; it is a placeholder until the owner deploys it.

## Deploying the public log

What the owner needs to do, in order:

1. **Make the key** on a trusted machine, offline if possible:

   ```sh
   go run ./tools/sumdb -genkey sum.vexlang.org
   ```

   It prints the signer key (`PRIVATE+KEY+…`) and the verifier key. The name is part of the key and of every tree head, so pick the final host name now.

2. **Store the signer key** in a secrets manager (Google Secret Manager, since the website already runs on Firebase, or a cloud KMS), with an offline backup on paper or a hardware token held by two people. The server reads it from `VEX_SUMDB_KEY` or a file given by `-key`. Never commit it, put it in CI logs, or bake it into an image.

3. **Run the server** on a host with a persistent disk:

   ```sh
   go run ./tools/sumdb -key /run/secrets/sumdb.key -data /var/lib/vexsum -addr :8080
   ```

   `-data` holds `records`, the append-only list of records, which is the log; back it up and never edit it. `cache` beside it holds the packages the log has downloaded and can be deleted. `-hosts` limits which git hosts the log fetches from (by default GitHub, GitLab, Codeberg and Bitbucket), so it can't be made to fetch from inside its own network. Put it behind HTTPS at `https://sum.vexlang.org`, with a rate limit on `/lookup`, since a lookup of an unseen version clones a repository.

4. **Build the key into vex**: set `defaultSumDB` in `compiler/packages/sumcheck.go` to the verifier key, change the "(default: none yet)" in `vex help get` and the docs, and release. From then on every `vex get` checks new versions.

5. **Watch it**: alert on errors and on the records file shrinking or changing anything but its end. Publish the verifier key on the website so others can audit the log.

The reference server keeps the whole tree in memory and recomputes proofs, which is fine for tens of thousands of records. Before the log grows past that, or to put it behind a CDN, store the tree's hashes and serve tiles; neither changes what clients check.

### Key management

- **One key, one log.** The verifier key in vex is the only thing clients trust. Anyone with the signer key can sign a forked history, so it must stay secret; a client that has seen the real history will detect the fork, but a new client won't.
- **Rotation.** A key can't be swapped inside a log, because clients bind the log's name to the key. To rotate, start a new log with a new name (`sum2.vexlang.org`), have it record the versions of the old one, ship a vex with its key as the default, and keep the old log read-only until old vex versions are rare.
- **Compromise.** If the signer key leaks, stop the log, publish the last tree head signed before the leak, rotate as above, and ship a vex that refuses the old key.
- **Witnesses.** The note format allows more signatures. Independent witnesses that cosign tree heads after checking consistency would protect new clients from a forked log too; clients ignore unknown signatures today, so they can be added later.

## Alternatives considered

- **No log, trust on first use** (the lock file only). Simple, but the first `vex get` on each project trusts whatever the repository serves that day; a moved tag is caught only if someone else locked the old one.
- **A package mirror that stores code**, as pub.dev and crates.io do. It also guards against deleted repositories, but means storing and serving every package, which the packages design ruled out; a mirror can be added later and checked against the log.
- **Signing by authors** (Sigstore, signed tags). Protects against a compromised host but needs every author to set up keys, and doesn't stop an author moving their own tag.
- **Tiles instead of proof endpoints.** See [Protocol](#protocol): planned for scale, not needed to start.
- **Including the commit in records.** Ties the hash to one commit, but recreating a tag on an identical tree would look like an attack.
