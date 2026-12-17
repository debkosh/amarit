# Self-updating programs

For developers: embed the amarit library so every installed copy of your
program can update itself from a release manifest, verify what it
downloads, swap in place and roll back on its own. The
[README](../README.md) has the short version, [spec.md](spec.md) the
manifest format.

## Make a program update itself

An `amarit.json` at the repository root is the project's configuration,
read by `amarit release` to write the manifest and carried by the binary
so it knows where to look:

```json
{
  "project": "termulaa",
  "releases": "https://github.com/debkosh/termulaa/releases/latest/download/releases.json",
  "release": {
    "targets": ["darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64"],
    "asset": "termulaa-{os}-{arch}-v{version}",
    "url": "https://github.com/debkosh/termulaa/releases/download/v{version}/{asset}"
  }
}
```

The file reaches the binary one of two ways, the author's choice. Stamped
at build, so the program needs nothing but the one call:

```go
import "github.com/debkosh/amarit"

func main() {
    amarit.Start() // reads the stamped amarit.json
    // the program as before
}
```

```sh
go build -ldflags "$(amarit stamp -version 0.5.3)" ./cmd/app
amarit release -version 0.5.3 -dist release        # writes releases.json
```

Or embedded by the program itself, for a project whose users install it
with `go install`, which passes no linker flags; the version is then the
module version Go records in every such build:

```go
//go:embed amarit.json           // a copy of the file next to main, or the file itself if main lives at the root
var projectFile []byte

func main() {
    amarit.Start(amarit.ProjectFile(projectFile))
}
```

A program with no `amarit.json` at all says the same things in code:
`amarit.Start(amarit.Project("app"), amarit.Releases(url), amarit.Version(v))`.
Whatever carried them, the values meet in one place; nothing is derived
from a module path or a hosting convention. A build that carries none of
them is inert and says so when asked (`app update --check`).

Then every installed copy can update itself:

```sh
app update                        # check, verify, swap, restart, print the version, exit
app update --check                # say what is available, change nothing
app --auto-update[=canary]        # the same on a loop, hourly unless told otherwise
app --update-url https://mirror/releases.json
app --auto-update --update-interval 5m
```

A stateful program adds hooks: `amarit.Start(amarit.Handoff(fds), amarit.Drain(fn), amarit.Healthy(fn))`.
`Handoff` returns the descriptors (listeners, PTY masters) that must survive
the restart; the new process gets them back from `amarit.Inherited()` with
the names it gave them, so an update keeps every connection and terminal.
`amarit.HandoffValues(fn)` carries small named strings the same way, for
what is not a descriptor: the pid and port of a child process the program
re-adopts after the restart. The new process reads them once with
`amarit.InheritedValues()`; the variable is cleared so nothing it starts
sees them.
A program that gets its listener from `amarit.Listen(addr)`, because amarit
[holds its port](daemon.md#a-port-that-stays-open), needs no `Handoff` for
it: an update in place carries that socket on by itself.

The layers, later ones winning: the module version Go recorded in the
binary (the version only), the stamped file, options in code in the order
given (`amarit.ProjectFile(data)`, `amarit.Interval(5*time.Minute)`,
`amarit.Key(k)`, ...), the environment, the command line. So `"interval":
"5m"` in `amarit.json` is the program's own cadence,
`AMARIT_UPDATE_INTERVAL=30m` in a unit's environment changes it for that
install, and `--update-interval` wins for one run. `amarit.BuildVersion()`
is the version the build carries, for the program's own banner.

Whether the loop runs at all follows the same layers. Auto-update is off
unless somebody said otherwise, and nothing is detected: a project that
wants its users to opt *out* instead of in puts `"auto_update": true` in
`amarit.json` (or `amarit.AutoUpdate(true)` in code); a program running as
an amarit unit has it on (the operator said "keep this current" by putting
it there); `AMARIT_AUTO_UPDATE=1` or `=0` in the environment overrides
both; `--auto-update` or `--no-auto-update` on the command line wins over
everything.

Several processes on one binary (a unit with `instances`, or units that
share a program) take turns through a lock beside the binary, so the file is
swapped once; but each then restarts on its own schedule, within the hour.
For a service stack, give such units `"AMARIT_AUTO_UPDATE": "0"` and update
them together with `amarit update`, below.

## Update a service you build locally

A program that runs as amarit units on the machine it is built on needs no
release host. Point `releases` at a directory and leave `release.url` out,
so each asset is named relative to the manifest:

```json
{
  "project": "app",
  "releases": "/srv/app/releases/releases.json",
  "release": { "targets": ["linux/amd64"], "asset": "app-{os}-{arch}-v{version}" }
}
```

Build with the stamp and release into that directory:

```sh
go build -ldflags "$(amarit stamp -version 1.4.0)" -o /srv/app/releases/app-linux-amd64-v1.4.0 ./cmd/app
amarit release -version 1.4.0 -dist /srv/app/releases -out /srv/app/releases/releases.json
```

Then bring the running units onto it:

```sh
amarit update -check              # what every unit built with amarit would do
amarit update                     # all of them
amarit update 'web-*' -rolling    # some of them, one instance at a time
```

`amarit update` runs each program's own `<binary> update` once per binary,
however many units share it, with the unit's working directory and
environment; then it restarts the units whose binary changed and leaves the
rest alone, so it is safe to run after every build. If a restart fails (an
instance exits, a rolling restart stops), it puts the previous binary back
from `<bin>.amarit/prev`, restarts the units, keeps the rejected binary as
`<bin>.amarit/bad`, and says so. A unit named outright whose program was not
built with amarit is an error; with no names such units are skipped and
listed.

## A program that installs itself

The in-place updater renames one binary. A program whose installed form is
several files, a macOS application bundle for one, keeps the check and the
verified download and does the rest itself:

```go
c, err := amarit.NewClient(stateDir, "stable",
    amarit.Project("app"), amarit.Version(running), amarit.Releases(url))
d, err := c.Check(ctx)                       // the manifest's decision for this version and target
if d.Update {
    path, err := c.Download(ctx, d, downloadDir) // size and sha256 checked as it streams
    // unpack, run the program's own checks, stage, swap, restart
    // c.Reject(d.Version) if those checks fail, so it is not offered again
}
```

`stateDir` holds the install id and the state kept between runs, which the
in-place updater keeps beside the binary; a signed bundle has no such place.

It also holds what a person picks in the program, `settings.json`, shared
by every copy that uses the same directory. `c.SetChannel("dev")` switches
the channel; `c.Check` reads it each time, so the other copies follow from
their next check. `c.SetAutoUpdate(false)` records the automatic-updates
switch and `c.AutoUpdate()` reads it back, the project's `auto_update`
until someone chooses; the program runs its own checks and consults it.
The updater never goes back a version, so a copy on a dev build that picks
stable stays on that build until a stable release passes it.
The manifest, the asset pattern and `amarit release` are the same as for a
binary, with the bundle's archive as the asset.

For an app a person uses, `amarit/appupdate` is the whole updater around
the Client, with no interface of its own, and `amarit/macapp` installs a
macOS bundle: [appupdate.md](appupdate.md).

## Keep an Android app current

The same manifest, consumed from Kotlin: the library in [`android/`](../android/)
checks it, compares against the installed `versionCode`, downloads and
verifies the APK, and hands it to the package installer, where the user taps
Install. Platform APIs only, minSdk 26.

```kotlin
// settings.gradle.kts: maven("https://jitpack.io") among the repositories
// build.gradle.kts:    implementation("com.github.debkosh:amarit:v0.6.0")
// AndroidManifest.xml: <uses-permission android:name="android.permission.REQUEST_INSTALL_PACKAGES" />

override fun onCreate(savedInstanceState: Bundle?) {
    super.onCreate(savedInstanceState)
    Amarit.start(this)          // reads assets/amarit.json; inert, and says so, without one
}
```

`assets/amarit.json` is the repository's `amarit.json`, copied in by the
build (a six-line Gradle task; see the etchosts project for one). With
`"auto_update": true` in it the app checks on a schedule and prompts; the
user's switch, `Amarit.current?.autoUpdate = false`, turns that off, and
`channel = "latest"` follows another channel. Without it, nothing runs
until the app's own button calls `checkNow(activity)`.

The prompt is a bottom sheet: the version, its notes, Update and Later.
It follows the system's theme and accent unless the app gives its own:

```kotlin
Amarit.start(this, Amarit.dark(true), Amarit.accent(0xFF34D399.toInt()))
```

`dark` is for an app that is always dark (or, with `false`, always light).
Later, the back gesture and a tap outside the sheet put that version off for a
day: no sheet on open and no notification. `checkNow`, behind the app's own
button, still offers it. Skip this version, in the sheet's ⋮ menu, waits for a
newer release. A release marked critical, or an app below `min_version`, is
offered each time. The notes come from `amarit release -notes`, a few short lines
(one starting `- ` is a list item) or a URL, shown as a What's new link.

CI publishes the APK and the manifest together. With the amarit CLI
installed on the runner (`go install github.com/debkosh/amarit/cmd/amarit@latest`):

```sh
amarit release -version 0.2.1 -version-code 3 -notes "- Faster start" -dist dist -out dist/releases.json
amarit release -version "0.2.1+g${sha::7}" -version-code 3 -channel latest \
    -asset app-latest.apk -url "https://github.com/o/r/releases/download/latest/{asset}" \
    -dist dist -out dist/releases.json -prune
```

The `android` target has no arch and carries the APK's `versionCode`; an
equal code with a new version string is a rebuild, which is how a rolling
channel updates phones on every push without bumping the code (spec,
section 3). On GitHub the manifest lives on the rolling pre-release
(`releases/download/latest/releases.json`), since `releases/latest/download/`
skips pre-releases. One signing key for every channel, or the platform
refuses the update.

`-prune` drops the release the run's channel pointed at until now, unless
another channel still points at it, so each rolling build replaces the one
before and the stable releases stay.

## Channels

A manifest carries several channels, `"channels": {"stable": "0.3.8", "dev":
"0.3.9-dev.202611201415"}`, and each copy follows one. A rolling channel,
a build for every change that lands, names its builds so semver orders them:

```sh
V=$(amarit next-version -pre dev 0.3.8)   # 0.3.9-dev.<UTC minute>
```

The next patch with the channel and the minute sorts after 0.3.8, after
every earlier dev build, and before 0.3.9, so a desktop copy on dev takes
each build and then the release 0.3.9 when it ships. `0.3.8+g<sha>` does
not work on the desktop: semver ignores build metadata for order, and the
updater takes only a newer version.

An APK's `versionCode` comes from the same name with its pre-release part
dropped, `major*1000000 + minor*1000 + patch`:

```sh
CODE=$(amarit version-code "$V")          # 3009 for 0.3.9-dev.* and for 0.3.9
```

Give it to the APK build and to `amarit release -version-code`. Every dev
build of 0.3.9 and the release 0.3.9 share 3009; a phone takes an equal
code with a newer name as an update, so it follows the dev builds and then
the release (spec, section 3). A Gradle build that computes the code
itself uses the same formula.

On GitHub the manifest of every channel lives on one release with a fixed
tag, `https://github.com/o/r/releases/download/channels/releases.json` in
`amarit.json`'s `releases`; `releases/latest/download/` will not do, since
it skips pre-releases and moves with each stable release. `amarit publish`
is `amarit release` against that release, through the `gh` CLI and its
login:

```sh
amarit publish -github o/r -tag channels -version "$V" -version-code "$CODE" \
    -channel dev -url '{asset}' -dist dist -prune dist/App-$V.dmg dist/App-$V.apk
```

It creates the `channels` pre-release if it is missing, downloads its
`releases.json` (the first time, the latest release's, which is where
copies from before channels read), merges the version in, uploads the
version's assets that live on the tag (here every target, `-url '{asset}'`
naming them beside the manifest) and the files named after the flags, then
the manifest, all with `--clobber`. `-prune` drops the dev build this one
replaces from the manifest and deletes its files from the tag: the files
whose names carry its version, unless the longest version a name carries
is one the manifest still has. A manifest there that does not parse stops
the publish before anything is uploaded. Run one publish at a time (a CI
concurrency group): two at once each merge into the manifest they fetched,
and the later upload loses the other's version.

One platform can go out before another. `-target darwin/arm64`, repeatable,
releases only the targets named, which must be in `release.targets`; a
version already in the manifest keeps its other targets' assets, so a later
run with `-target android` for the same version adds the APK beside the Mac's
zip. A copy whose target the channel's version has no asset for yet is not
offered an update and stays on the version it runs. `-version-code` is
needed only when `android` is among the run's targets.

A stable release keeps its own numbered release with its notes, and
publishes into the same manifest. With `release.url` in `amarit.json`
naming the numbered release (`.../download/v{version}/{asset}`), the assets
are not on `channels`, so only the manifest goes there. The numbered
release comes first, so the manifest never names a file not there yet:

```sh
gh release create "v$VERSION" dist/App-* --title "$VERSION" --notes-file notes.md
amarit publish -github o/r -tag channels -version "$VERSION" -version-code "$CODE" -dist dist
```

## Moving the manifest

A copy reads the address it was built with, `releases` in its
`amarit.json`, and nothing tells it of another. To move the manifest, to a
fixed-tag release for channels or to another host, release a version
whose `releases` is the new address, and from then on publish the same
manifest to both addresses: copies that predate the move find the new
version at the old one, and once they take it they read the new one. Old
copies follow the channel they were built with, normally stable, so the
old address needs only what a stable release publishes. Moving from
`releases/latest/download/` to `channels`, each stable release goes on
carrying the manifest as its own asset, after `amarit publish` wrote it:

```sh
gh release upload "v$VERSION" dist/releases.json --clobber
```

Stop when you are willing to strand any copy that has not updated since
the move; nothing on the client side reports which address it read.

## How an update runs

```
check manifest → download, hash → verify, smoke test → swap in, keep prev → restart
                                                                            │
                        running the new version ◀── healthy? ──── no ──▶ restore prev
```

Every check before the swap fails closed and leaves the running binary
untouched. A version that does not report healthy within three starts is
rolled back without anyone logging in. Restart is in place (same PID,
inherited descriptors). `"restart": "overlap"`, the new process started
beside the old one for zero downtime, is in the spec and not built yet: it
restarts in place too.

## The manifest

`releases.json`, published as a release asset:

```json
{
  "spec": 1, "project": "termulaa", "published": "2026-10-09T10:00:00Z",
  "min_version": "0.5.0",
  "channels": { "stable": "0.5.2", "canary": "0.5.3" },
  "releases": {
    "0.5.3": { "rollout": 25, "assets": { "darwin/arm64": { "url": "…", "sha256": "…", "size": 7908066 } } }
  }
}
```

`min_version` is the floor and the kill switch; channels point at versions.
Signing (ed25519, minisign format) is an add-on tier, never a prerequisite,
and not built yet: a `key` is recorded and no signature is checked.
Full format: [spec.md](spec.md).
