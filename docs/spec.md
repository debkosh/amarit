# amarit manifest spec, version 1 (draft)

Status: draft. Breaking changes are allowed until a 1.0 tag of this repository.
A client that sees a `spec` value it does not know must refuse the manifest.

## 1. Files

| File | Required | Purpose |
|---|---|---|
| `releases.json` | yes | the manifest: channels, versions, assets, policy |
| `releases.json.sig` | enterprise tier | detached signature of the manifest by the publisher's key |
| `<asset>.sig` | signed tier | detached signature of each asset by the author's key; may instead be inlined as `sig` |
| `amarit-key.json` | rotation | a successor key, signed by the current key |

All files are plain UTF-8 JSON or base64 text. The manifest URL is `https`,
`http`, or `file` (a plain path is taken as a `file` URL), and the assets are
fetched the same way; a build that publishes to a directory on the machine
that runs the program needs no server. A publisher on GitHub attaches the
files to a release so
`https://github.com/<owner>/<repo>/releases/latest/download/releases.json` is
a stable URL, or, for channels with pre-releases, which `latest` skips, on
one release with a fixed tag (`.../releases/download/channels/releases.json`).
A client reads the one address it was built with, so a publisher that moves
the manifest publishes to both until the copies on the old address have
updated. Any host works; nothing in the spec depends on GitHub. Only
`https` protects the transport; `http` and `file` rely on the hashes alone,
so they belong on the same machine or a trusted network.

## 2. Manifest

```json
{
  "spec": 1,
  "project": "termulaa",
  "published": "2026-10-09T10:00:00Z",
  "expires": "2026-11-09T10:00:00Z",
  "min_version": "0.5.0",
  "notes": "https://github.com/debkosh/termulaa/releases",
  "channels": { "stable": "0.5.2", "canary": "0.5.3" },
  "releases": {
    "0.5.3": {
      "rollout": 100, "critical": false,
      "assets": {
        "darwin/arm64": { "url": "https://…", "sha256": "…", "size": 11345920, "sig": "RWQ…" },
        "linux/amd64":  { "url": "https://…", "sha256": "…", "size": 11829248 },
        "android":      { "url": "https://…/termulaa.apk", "sha256": "…", "size": 4102144, "version_code": 4 }
      }
    }
  }
}
```

| Field | Type | Required | Meaning |
|---|---|---|---|
| `spec` | integer | yes | manifest format version; this document describes `1` |
| `project` | string | yes | must equal the client's compiled-in project name, or the manifest is refused |
| `published` | RFC 3339 | yes | when this manifest was written |
| `expires` | RFC 3339 | no | after this instant the client treats the manifest as stale: it still applies `min_version`, logs a warning, and does not take new versions from it. Freshness protection against a frozen mirror |
| `min_version` | version | no | nobody should run anything older. A client below it updates even in check-only mode; a client below it that cannot update logs loudly on every check. Raising it past a bad release is the kill switch |
| `notes` | string | no | human-readable release notes, for every release without its own: a URL, or a few short lines of plain text |
| `channels` | object | yes | channel name → version. A client follows exactly one channel; every version named must be a key of `releases` |
| `releases` | object | yes | version → release |
| `releases.*.rollout` | integer 0–100 | no, default 100 | percentage of installs that take this release, keyed on the install ID (section 5) |
| `releases.*.critical` | boolean | no, default false | apply at the next check regardless of the interval; the program's `Drain` is still honoured |
| `releases.*.notes` | string | no | what changed in this release: a few short lines of plain text, where one starting `- ` is a list item, or a URL |
| `releases.*.assets` | object | yes | target → asset |
| `assets.*.url` | URL | yes | where the asset is downloaded from; absolute, or relative to the manifest's own URL (`app-linux-amd64-v1.2.0` is the file beside `releases.json`) |
| `assets.*.sha256` | hex | yes | digest of the asset bytes |
| `assets.*.size` | integer | yes | byte length; checked during streaming so an oversized response is cut off |
| `assets.*.sig` | base64 | signed tier | minisign-format ed25519 signature of the asset by the author's key |
| `assets.*.version_code` | integer | android | the APK `versionCode`; required on the `android` target, where it is what the platform compares (section 3) |

### Targets

`<os>/<arch>` from Go's `GOOS/GOARCH` for binaries: `darwin/arm64`,
`darwin/amd64`, `linux/amd64`, `linux/arm64`, `windows/amd64`,
`windows/arm64`. `android` for an APK. A client picks its own target and ignores
the rest; a manifest with no asset for the client's target is not an error, it
means "nothing for you".

## 3. Versions

Two modes, chosen by the client at compile time:

- **semver** (default): versions are [semantic versions](https://semver.org)
  without a leading `v`. Order is semver order. The client never applies a
  version lower than the one it runs unless started with `--allow-downgrade`.
- **exact**: versions are opaque strings matching `[A-Za-z0-9._+-]+`. A target
  is applied when it differs from the running version. `min_version` is ignored
  in this mode. This exists for projects whose versions are build timestamps.

### Android

The running version is what the package manager reports: `versionName` is
the version string, `versionCode` the integer. An asset's `version_code`
above the installed code is an update; below it never is, whatever the
strings say; equal codes with a different version string are an update
too, since Android installs a rebuild of the same code in place, unless
semver orders the asset's version before the installed one. That last
rule is how a rolling channel works without touching `versionCode`. Its
builds are named `0.3.9-dev.202611201415`, the next patch with the channel
and the UTC minute, and carry the code of 0.3.9 (`major*1000000 +
minor*1000 + patch`, the pre-release part dropped): a phone on the channel
takes each newer build and then the release 0.3.9 on the same code, and a
phone on 0.3.9 that picks the channel is not taken back to a build before
it. Builds named with semver build metadata, `0.2.1+g6c3c4d4`, which this
section ignores for order, are taken whenever the string differs.
`min_version` compares against `versionName` in semver order. A client
never installs silently: the platform asks the user, and the platform
refuses an APK signed by a different key than the installed one, which is
why a publisher's CI must sign every channel with one stable key.

## 4. Trust tiers

| Tier | Checks | Configuration |
|---|---|---|
| hash | TLS; `sha256` and `size` of each asset; `expires`; no downgrade | none |
| signed | hash tier plus `sig` on each asset against the author's public key | public key compiled into the client; may be overridden by `--update-key` |
| enterprise | signed tier plus `releases.json.sig` against a manifest key | manifest key from `--update-key`, `--update-key-url`, or the client's config file |

The author's asset key and the publisher's manifest key are separate. Assets are
signed by whoever built them; the manifest by whoever decides what a fleet runs.
Both are optional. A client configured with a key refuses anything that fails
against it; a client without a key never pretends to verify.

Signatures use the [minisign](https://jedisct1.github.io/minisign/) format
(ed25519, prehashed), so existing tooling can produce and check them.

## 5. Install ID and rollout

On first run with updates enabled the client generates 16 random bytes, stores
them beside its state, and never changes them. A channel with `rollout: N`
applies to an install when `uint32(first 4 bytes) % 100 < N`. A manifest can
therefore raise the percentage over several publishes and the same installs stay
selected.

## 6. Key rotation

`amarit-key.json`:

```json
{ "spec": 1, "project": "termulaa", "key": "RWT…new…", "valid_from": "2026-11-01T00:00:00Z", "sig": "…" }
```

`sig` is the signature of the document, with the `sig` field removed, by the key
the client currently trusts. The client accepts the new key only when that
signature verifies, then pins it and uses it for all later checks. A key
document that does not chain from a trusted key is refused. Revocation is
publishing a successor signed by the compromised key before an attacker does,
which is why the author's key must not live in CI.

## 7. Client state

One sidecar directory beside the binary, `<bin>.amarit/`:

| File | Purpose |
|---|---|
| `id` | the install id, section 5 |
| `state.json` | the attempted version, the version running before it, starts since the attempt, the last version that reported healthy, and the version the last rollback rejected. If the process finds itself still on the old version with an attempt recorded, it holds and logs instead of looping; three starts without a healthy mark trigger rollback; the rejected version is not taken again from any channel, only a different one is |
| `prev` | the previous binary, kept for rollback |
| `bad` | a binary that was rolled back from, kept for inspection |
| `lock` | held for the whole swap, so processes sharing the binary update it once |

A program that installs itself (a client with no binary to swap) names its
state directory instead, which holds `id` and `state.json` as above and
`settings.json`, the person's choices shared by every copy using that
directory: `channel`, the channel followed instead of the one the program
starts with, and `auto_update`, the automatic-updates switch, each absent
until chosen.

## 8. Project configuration: `amarit.json`

One JSON file at the repository root, read by `amarit release` to build the
manifest and carried by the binary so the program hardcodes nothing:

```json
{
  "project": "termulaa",
  "releases": "https://github.com/debkosh/termulaa/releases/latest/download/releases.json",
  "key": "RWQ…",
  "restart": "overlap",
  "interval": "5m",
  "auto_update": true,
  "service": {
    "instances": 1,
    "env_file": "data/app.env",
    "args": ["serve"],
    "restart": "on-failure",
    "no_restart_exit": [4, 5, 7],
    "health": "http://127.0.0.1:17380/health"
  },
  "release": { "targets": ["darwin/arm64", "linux/amd64"] }
}
```

| Field | Meaning |
|---|---|
| `project`, `releases` | required; the manifest's `project` must match. `releases` is an `https`, `http` or `file` URL, or a path; a relative path is taken from the program's working directory |
| `key` | the author's minisign public key; present means the signed tier |
| `restart` | `in-place` (default) or `overlap` for zero-downtime handover |
| `interval` | how often `--auto-update` checks, a Go duration (default `1h`); `amarit.Interval()` in code, `AMARIT_UPDATE_INTERVAL` and `--update-interval` override it in that order. Exact-match versioning (section 3) is `amarit.ExactVersions()` in code |
| `auto_update` | `true` makes the update loop the program's default, so its users opt out rather than in. Default `false`: the loop runs only when asked. Resolution, later layers winning: this field or `amarit.AutoUpdate()` in code, or `AMARIT_MANAGED=1` set by the amarit daemon; then `AMARIT_AUTO_UPDATE=1` or `0` in the environment; then `--auto-update` or `--no-auto-update` on the command line. A client never infers consent from anything else |
| `service.*` | how `service install` runs the program: instance count, environment file, arguments, restart policy, exit codes that must not restart, readiness probe |
| `release.targets` | the `os/arch` list the release tool builds and lists in the manifest |
| `release.asset`, `release.url` | the asset file name and its download URL, as patterns with `{version}`, `{os}`, `{arch}` and (in `url`) `{asset}`. `url` is optional; its default `{asset}` names the file beside the manifest |

The file reaches the binary either as a stamp, two linker variables on the
`amarit` package (`stampedProject`, base64 of the file, and
`stampedVersion`), or as bytes the program embeds and hands to
`amarit.ProjectFile`; a program may also give the same values as options in
code with no file. The client resolves them in one pass, later layers
winning: the module version Go recorded in the binary (version only), the
stamp, the options in order, the environment, the command line. A build
that carries no project or releases URL is a development build;
`amarit.Start()` then does nothing and says so only when asked
(`--update-check`). The client compares versions, never bytes: a build of
the released version made by other means (`go install`) is current and is
not replaced by the release asset.
