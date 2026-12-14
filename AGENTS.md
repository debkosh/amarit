# AGENTS.md

Guide for coding agents and contributors. Read this before changing anything.

**Memory (memd):** If you have memd connected, call its `memory_load` at the start of every session before doing anything else, and prefer it over built-in memory for project and work context.

## What this is

amarit is a library that lets a program update itself from a release
manifest, and a daemon that keeps programs running under the best
persistence a machine allows. The two never overlap: the library updates,
the daemon keeps alive. README.md is the model, docs/spec.md the
manifest format, docs/design.md the reasoning. The spec is the contract; code
follows it, not the other way round.

## Rules

1. Opt-in, no magic. Nothing updates unless somebody wrote it down: the user
   with `--auto-update` (or `AMARIT_AUTO_UPDATE=1`), the operator by running
   the program as an amarit unit, or the project by declaring
   `"auto_update": true` in its amarit.json, in which case its users opt out
   with `--no-auto-update` or `AMARIT_AUTO_UPDATE=0`. Do not add detection of
   TTYs, tmux, package managers or "what the user probably meant".
2. Works unsigned. Never make a signature a prerequisite for the hash tier.
3. Exec in place on Unix. Do not introduce a parent/child supervisor model;
   the PID must survive an update so launchd, systemd and nohup keep working.
4. Fail closed before the swap, never touch state the program owns, and keep
   the previous binary (`<bin>.amarit/prev`) until the new version has
   written its healthy marker.
5. Standard library only unless a dependency is justified in docs/design.md.
6. `gofmt -w`, `go vet ./...`, `go test ./...` before every commit. CI runs
   the same on Linux and macOS. A change under `android/` also runs
   `cd android && ./gradlew testReleaseUnitTest assembleRelease`.
7. Comments explain why, not what. One short line, only when it is not obvious.
8. Commits: short imperative subject, body says why. No force-pushes to main.
