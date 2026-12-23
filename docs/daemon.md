# The amarit daemon

The reference for running programs with amarit: what a unit can say, how
the daemon keeps itself current, and exactly who runs as whom. The
[README](../README.md) has the quick start.

## Units

A unit is a JSON file in `~/.amarit/units/`; `amarit run` writes a plain
one, and you can edit it (then `amarit restart <name>` to apply). The
daemon picks changes up within seconds. Everything a unit can say:

```json
{
  "name": "worker",
  "binary": "/usr/local/bin/worker",
  "args": ["-id", "{instance}", "-model", "http://127.0.0.1:8090"],
  "env": {"WORKER_ID": "w{instance}", "AMARIT_AUTO_UPDATE": "0"},
  "env_file": "/etc/worker.env",
  "dir": "/var/lib/worker",
  "instances": 8,
  "restart": "on-failure",
  "no_restart_exit": [3],
  "stop_timeout": "60s",
  "limits": {"nofile": 65536},
  "listen": ["127.0.0.1:81{instance}"]
}
```

| Field | Meaning |
|---|---|
| `instances` | run N copies, named `worker@1` .. `worker@N` in `ls`, logs and status. Each gets `AMARIT_INSTANCE=<i>`, and `{instance}` in `args` and `env` values becomes its number. Change the number and the daemon adds or removes copies, highest numbers first. `stop`, `start`, `restart` and `logs` take `worker` (every copy) or `worker@3` |
| `restart` | `always` (default), `on-failure`, or `never`; `no_restart_exit` lists exit codes that mean "leave it down". Restarts back off from 1 s to 1 min; a deliberate `amarit restart` resets that and is not counted. A start that fails, say because `dir` is gone, follows the policy too: `never` leaves the unit exited until its file changes or you restart it |
| `stop_timeout` | a stop or restart sends SIGTERM to the program's whole process group, its own children included, waits this long (default `10s`), then SIGKILLs whatever is left. Children a crashed program leaves behind are stopped the same way |
| `limits` | resource limits for the program; `nofile` is the open-files limit. Set from inside the process by starting it through amarit itself, so the pid is still the program's. A value above the hard limit takes the hard limit and says so in the log |
| `listen` | TCP addresses, `host:port`, that the daemon opens and holds for the program, [below](#a-port-that-stays-open). Copies cannot share one: with `instances` above 1 each address needs `{instance}` |
| `env`, `env_file`, `dir` | extra environment, a file of `KEY=VALUE` lines read at start, the working directory |

Every unit also gets `AMARIT_MANAGED=1` and `AMARIT_UNIT=<name>`. Output
goes to `~/.amarit/logs/<name>.log`, rotated at 10 MB with one previous
file kept, while the program runs.

`amarit run` and `amarit start` look for a launchd job or systemd unit that
already runs the same binary and refuse, naming it and the command that
removes it: two supervisors for one program restart it in a loop. `-force`
overrides when you mean it.

Stopping the daemon never stops its units, and a new daemon adopts them.
The daemon never touches a unit's binary: updates are the program's own
business, below.

## A port that stays open

A program that opens its own port refuses every caller from the moment it
stops until the next one listens. With `"listen": [":8080"]` the daemon
opens the port, keeps it, and gives it to each process it starts. The
program takes it with one line, which opens the port itself when amarit did
not start it:

```go
ln, err := amarit.Listen(":8080") // written as in the unit
```

Callers that arrive while no process is accepting wait in the socket's
queue. How long depends on why:

- **`amarit restart`, `amarit update`.** The old process gets SIGTERM and
  has `stop_timeout` to stop accepting and finish what it is serving. The
  next one starts as soon as it has left, and never beside it. New callers
  wait for all of that, so a long drain is a long wait. A program that
  ignores SIGTERM makes them wait the whole `stop_timeout`, and one that
  keeps accepting cuts them off when it ends. In Go, close the listener and
  wait a moment before `http.Server.Shutdown`: it drops connections it has
  accepted but not read from yet.
- **A crash.** What the process was serving is cut. The next one starts
  after the usual backoff, 1 s at first and up to 1 min for a program that
  keeps failing, and callers wait that long where they were refused before.
- **The queue is the system's** (`kern.ipc.somaxconn`, 128 on macOS;
  `net.core.somaxconn`, 4096 on Linux). When it is full, further callers
  wait for their own connection attempt to time out or get through.

The port closes, and callers are refused, when nobody is going to answer:
the unit is stopped or removed, its restart policy left it exited, or the
address was taken out of the unit. An address that cannot be opened is a
failed start, shown by `amarit ls` and tried again with the backoff, or left exited under `never`. A
change to `listen` takes effect at the program's next start; if the running
program opened that port itself, that one restart still has a gap.

When the daemon updates itself the ports stay open: they pass to its new
version. When the daemon stops or dies, the running program keeps serving
on its port, but the daemon that comes next cannot get the socket back. The
port is then closed at the program's next restart, from its exit until the
new one starts, and held again after that. Holding a port is for macOS and
Linux.

## Jobs

A unit is kept running, and comes back after a daemon restart or a reboot.
A command meant to run once, a build or a test run, is a job:

```sh
amarit job [-name N] [-dir D] [-env-file F] [-log F] [-timeout D] [--] <command> [args...]
```

- It runs once and nothing starts it again: not a daemon restart, an update
  or a reboot.
- It runs off the shell that started it, in a session of its own, with that
  shell's environment, in its directory unless `-dir` names another, and with
  `-env-file`'s lines added.
- A small amarit process, the job's keeper, waits for it. The daemon plays no
  part, and the keeper runs from its own image, so updating the daemon or
  replacing the amarit binary cannot stop or orphan a running job.
- `amarit jobs` lists the jobs running now; `amarit logs [-f] N` and `amarit
  stop N` take a job's name. Stop sends SIGTERM to the job's process group,
  and SIGKILL to what is left 10 s later.
- `amarit wait N` blocks until the running job N ends, prints how, and
  exits with its code (128 plus the signal's number for a job a signal
  ended). The keeper tells every waiter connected when the job ends; nothing
  is kept for a waiter that comes later.
- `-log F` appends the output to F and, at the end, one line saying how it
  ended: `amarit job N: exit 3`, `amarit job N: killed: terminated`. A job
  without `-log` has its output in `~/.amarit/jobs/N.log` while it runs.
- `-timeout D` (`90m`, `2h`) stops a job still running D after it started,
  as `amarit stop` does, so a command that hangs cannot hold what it holds
  for good. Its last line is `amarit job N: timed out after 2h`, `amarit
  wait` exits 124 as timeout(1) does, and `amarit jobs` shows the limit
  (`12m3s of 2h`). Whether a quiet job is stuck is the caller's call, not
  amarit's: it only keeps the limit it was given.
- amarit forgets a job once it ends: its record, and its log when it had no
  `-log`, go. A job a reboot ended leaves a `-log` file with no last line,
  and the next `amarit jobs` forgets it.

The default name is the command's and the time, `make-20261120-151500`; a
name in use by a running job is refused.

## The daemon updates itself

The daemon does keep *itself* current, using the library like any other
program: it declares auto-update its default (amarit's own `amarit.json`
says the same), so `amarit daemon` checks
[amarit's releases](https://github.com/debkosh/amarit/releases) hourly,
verifies, swaps the binary and restarts in place. The pid does not change,
launchd or systemd notice nothing, and the units stay its children and are
adopted with their pids; a version that cannot come up three times is
rolled back. The log says so: `amarit v0.5.2: daemon 4745 supervising
...` and `auto-update on: amarit 0.5.2, channel stable, every 1h0m0s`.
`AMARIT_AUTO_UPDATE=0` in the job's environment, or `amarit daemon
--no-auto-update`, turns it off. Only the daemon checks; `amarit ls` and
the other short commands run whatever is installed. A `go install` build
knows its version from the module Go recorded in it and updates the same
way: it takes the next release, not the one it already is.

## Who runs as whom

amarit grants no privilege you did not have. The daemon and every unit run
as the user who installed it; root is used once, to register the daemon
with the init system, and not again. The user may be root: root itself
running `amarit install --system` gets a daemon of its own that runs as
root (below).

```text
init system: launchd / systemd                        runs as root
  |
  +-- service file, root-owned, names a user
  |     /Library/LaunchDaemons/com.amarit.daemon.plist   UserName=you
  |     /etc/systemd/system/amarit-you.service           User=you
  |
  +--> amarit daemon                                    runs as you
         reads  ~/.amarit/units/      (wanted state)
         writes ~/.amarit/run/, logs/ (observed state)
         |
         +--> units: web, worker@1..4, tunnel            run as you

  amarit run | stop | restart | update   --writes-->   ~/.amarit/
  (the CLI, as you; no socket, no port, no RPC)
```

| | `install` writes | owner | daemon runs as | survives a reboot with nobody logged in | sudo afterwards |
|---|---|---|---|---|---|
| macOS, `sudo amarit install --system` | `/Library/LaunchDaemons/com.amarit.daemon.plist`, `UserName=<you>` | root:wheel, 0644 | you | yes | only to remove the plist |
| macOS, `amarit install` | `~/Library/LaunchAgents/com.amarit.daemon.plist` | you | you | no: starts at login. With no desktop session (SSH into a headless Mac) a detached daemon is started instead | no |
| Linux, `sudo amarit install --system` | `/etc/systemd/system/amarit-<you>.service`, `User=<you>` | root, 0644 | you | yes | only to remove the unit |
| macOS, `amarit install --system` as root | `/Library/LaunchDaemons/com.amarit.daemon.root.plist`, `UserName=root` | root:wheel, 0644 | root | yes | it is root's |
| Linux, `amarit install --system` as root | `/etc/systemd/system/amarit-root.service`, `User=root` | root, 0644 | root | yes | it is root's |
| Linux, `amarit install` | `~/.config/systemd/user/amarit.service`, then `loginctl enable-linger <you>` | you | you | yes if lingering could be enabled; else the daemon stops at logout and the command prints the `loginctl` line to run | no |
| other | nothing: `install` refuses; `amarit run` starts a detached daemon | | you | no | no |

**`sudo amarit install --system`.** On macOS it writes the plist above,
owned by root as launchd requires, with `UserName` set to the account that
ran sudo, `HOME` at that account's home, `AMARIT_HOME` at its `~/.amarit`, and
`ProgramArguments` naming the amarit binary that ran the install, symlinks
resolved (normally `~/go/bin/amarit`, owned by you). On Linux it writes the
unit above with `User=`, the same two environment variables, `ExecStart=<that
binary> daemon`, `Restart=always`, enabled for `multi-user.target`. `sudo
amarit uninstall` removes that LaunchDaemon or unit, and only that one.

**`amarit install --system` as root.** With no `SUDO_USER` (or
`SUDO_USER=root`) the account is root: the same files, for root, with
root's home from the account database (`/var/root`, `/root`). The macOS
label is `com.amarit.daemon.root`, so it sits beside a user's
`com.amarit.daemon`; the Linux unit is `amarit-root`, beside
`amarit-<you>`. `sudo -i` and `sudo su` keep `SUDO_USER` set, so from those
shells it is `env -u SUDO_USER amarit install --system`. `amarit uninstall`
as root (no `SUDO_USER`) removes root's daemon and leaves every user's.
The install warns when the amarit binary or its directory can be written by
anyone but root, since the root daemon runs it and updates it in place:
install amarit to `/usr/local/bin` as root (the install script does) and
check that directory is root's; on Intel Macs with Homebrew it often is not.

**Root's base is root's home.** Every amarit command run as root (euid 0)
uses root's `~/.amarit` from the account database, whatever `$HOME` says,
unless `AMARIT_HOME` is set: sudo on macOS keeps the caller's `HOME`, and
`sudo amarit ls` must report root's daemon, not read or write the caller's
files as root. `amarit ls`'s first line, `daemon pid N <base>`, is how an
installer finds out whether a daemon is there for the account it runs as.

Installing over a detached daemon (one `amarit run` started) stops it
first; the service's daemon adopts its units.

**`amarit install`** without sudo takes what the account has: a LaunchAgent
when launchd has a session for your uid, a systemd user unit when
`systemctl --user` answers, with `loginctl enable-linger` attempted after it.
When neither is there, and when `amarit run` finds no daemon, it starts one
detached in its own session: that survives the terminal, not a reboot.

**Who the daemon runs as.** The installing user, in every form above, root
included. `sudo amarit run` with no root daemon installed starts a detached
one over root's `~/.amarit`.

**Who units run as.** The daemon's user. A unit has no user field. Each
unit starts in its own session, so its pid is its process-group id and a
stop reaches its children; a unit with `limits` is started through
`amarit __exec`, which sets them and execs the program. `env` comes from the
unit file, `env_file` is read at each start and never copied anywhere.

**How the CLI talks to the daemon.** Through files in `~/.amarit`, nothing
else: `units/<name>.json` is wanted state, `run/<name>.json` observed
state, `run/<name>.restart` and `run/<name>.stopped` are requests,
`daemon.pid` says who is running, `logs/<name>.log` is the output. The
daemon polls every two seconds. There is no socket and no port, so the
access rule is: whoever can write `~/.amarit` controls the daemon.

**Self-update without sudo.** The daemon's binary and every unit's binary
are files you own, so the library swaps them without root. That is safe
because the root-owned service file runs the user-writable binary *as you*.
The user line is the whole guarantee: were `UserName` or `User=` missing,
launchd or systemd would run a binary you can write as root, and anything
running as you could become root. amarit always writes the line. Root's own
daemon is the one case where the line says root, and there the binary must
be root's, which is what the install's warning checks.

**What it implies.** Whoever can write `~/.amarit/units` can make any
program run persistently as you, across reboots, without sudo. That is the
same power as your crontab or your shell's rc files, and it has the same
owner. Secrets belong in `env_file`, which the daemon reads at exec; `env`
is stored in the unit JSON. Today the directories are 0755 and the unit,
run, pid and log files 0644, so another local account that can traverse
your home can read them; issue
[#5](https://github.com/debkosh/amarit/issues/5) tightens them to
0700/0600.

**Other platforms.** On anything but macOS and Linux, `amarit install`
refuses (with or without `--system`); `amarit run` starts a detached daemon
as you, with no reboot survival. On Windows there are also no process
groups, no `limits`, and no in-place self-update. Windows is on the roadmap.
