package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/debkosh/amarit"
)

// label is the launchd job of a daemon that runs as a user; rootLabel is the
// one that runs as root, distinct so the two coexist on one machine.
const (
	label     = "com.amarit.daemon"
	rootLabel = "com.amarit.daemon.root"
)

// amarit's own project configuration: what amarit.json at the repository
// root says, repeated here. Go's embed cannot reach up to that file from
// this package, and the library package must not carry amarit's own project
// into every program that imports it, so the daemon says these three facts
// in code; TestSelfConfigMatchesProjectFile fails when the two drift. A
// release build also stamps the file in, and the two agree.
const (
	selfProject    = "amarit"
	selfReleases   = "https://github.com/debkosh/amarit/releases/latest/download/releases.json"
	selfAutoUpdate = true
)

// daemon is what the service manager (or a detached start) runs. It is the
// one amarit command that keeps itself current: it declares auto_update on,
// so the daemon checks amarit's own releases and execs the new version in
// place. The pid stays, launchd or systemd notice nothing, and the units
// stay its children and are adopted (the short-lived commands never check;
// they run whatever is installed). --no-auto-update or AMARIT_AUTO_UPDATE=0
// in the job's environment turns it off. A `go install` build knows its
// version from the module and updates like a release build.
func daemon(args []string) error {
	base := amarit.DefaultBase()
	d := amarit.NewDaemon(base)
	d.Version = buildVersion()
	amarit.Start(amarit.Project(selfProject), amarit.Releases(selfReleases), amarit.AutoUpdate(selfAutoUpdate),
		amarit.Healthy(d.Preflight), amarit.Drain(d.Drain), amarit.Handoff(d.Ports))
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	if err := fs.Parse(os.Args[2:]); err != nil { // Start stripped its own flags
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return d.Run(ctx)
}

// install keeps the daemon itself running the strongest way the machine
// allows, and says which it took. Every later `amarit run` inherits it.
func install(args []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	system := fs.Bool("system", false, "install for the machine (sudo): starts at boot with nobody logged in")
	if err := fs.Parse(args); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	base := amarit.DefaultBase()
	if *system {
		return installSystem(self)
	}
	switch runtime.GOOS {
	case "darwin":
		if launchctlOK("gui/" + uid()) {
			return installLaunchAgent(self, base)
		}
		fmt.Println("launchd cannot run per-user services for this account: it has no desktop login")
		fmt.Println("session (typical over SSH). Starting the daemon detached instead; it survives this")
		fmt.Println("terminal, not a reboot. For start-at-boot: sudo amarit install --system")
		return startDetached(self, base)
	case "linux":
		if systemdUserOK() {
			return installSystemdUser(self, base)
		}
		fmt.Println("no systemd user session for this account; starting the daemon detached instead.")
		fmt.Println("It survives this terminal, not a reboot. For start-at-boot: sudo amarit install --system")
		return startDetached(self, base)
	default:
		return fmt.Errorf("install is not supported on %s yet", runtime.GOOS)
	}
}

func uid() string { return fmt.Sprint(os.Getuid()) }

func launchctlOK(domain string) bool {
	return exec.Command("launchctl", "print", domain).Run() == nil
}

func systemdUserOK() bool {
	return exec.Command("systemctl", "--user", "show-environment").Run() == nil
}

func installLaunchAgent(self string, base amarit.Base) error {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	plist := filepath.Join(dir, label+".plist")
	if err := os.WriteFile(plist, []byte(plistFor(label, self, base, "")), 0o644); err != nil {
		return err
	}
	dom := "gui/" + uid()
	_ = exec.Command("launchctl", "bootout", dom+"/"+label).Run()
	signalDaemon(base)
	if out, err := exec.Command("launchctl", "bootstrap", dom, plist).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl bootstrap: %v: %s", err, strings.TrimSpace(string(out)))
	}
	fmt.Printf("installed %s as a LaunchAgent (starts when you log in); units in %s\n", label, base)
	return nil
}

// systemAccount is who a --system daemon runs as: the account that ran sudo,
// or root itself when nobody did.
func systemAccount() (*user.User, error) {
	if name := os.Getenv("SUDO_USER"); name != "" && name != "root" {
		return user.Lookup(name)
	}
	return user.LookupId("0")
}

// systemLabel is the LaunchDaemon's label for the account it runs as.
func systemLabel(u *user.User) string {
	if u.Uid == "0" {
		return rootLabel
	}
	return label
}

// systemdUnit is the system unit's name for the account it runs as.
func systemdUnit(u *user.User) string { return "amarit-" + u.Username }

func installSystem(self string) error {
	if os.Geteuid() != 0 {
		return errors.New("--system needs sudo")
	}
	u, err := systemAccount()
	if err != nil {
		return err
	}
	base := amarit.Base(filepath.Join(u.HomeDir, ".amarit"))
	if u.Uid == "0" {
		if why := writableByOthers(self); why != "" {
			fmt.Printf("warning: the root daemon runs %s, but %s; whoever can write it can run anything as root\n", self, why)
		}
	}
	switch runtime.GOOS {
	case "darwin":
		lbl := systemLabel(u)
		plist := "/Library/LaunchDaemons/" + lbl + ".plist"
		if err := os.WriteFile(plist, []byte(plistFor(lbl, self, base, u.Username)), 0o644); err != nil {
			return err
		}
		_ = exec.Command("launchctl", "bootout", "system/"+lbl).Run()
		signalDaemon(base)
		if out, err := exec.Command("launchctl", "bootstrap", "system", plist).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl bootstrap: %v: %s", err, strings.TrimSpace(string(out)))
		}
		fmt.Printf("installed %s as a LaunchDaemon running as %s (starts at boot); units in %s\n", lbl, u.Username, base)
	case "linux":
		unit := systemdUnit(u)
		if err := os.WriteFile("/etc/systemd/system/"+unit+".service", []byte(systemdSystemUnit(self, base, u)), 0o644); err != nil {
			return err
		}
		signalDaemon(base)
		if err := runAll([]string{"systemctl", "daemon-reload"}, []string{"systemctl", "enable", "--now", unit}); err != nil {
			return err
		}
		fmt.Printf("installed %s.service running as %s (starts at boot); units in %s\n", unit, u.Username, base)
	default:
		return fmt.Errorf("--system is not supported on %s yet", runtime.GOOS)
	}
	if u.Uid != "0" {
		fmt.Printf("from now on, 'amarit run ...' as %s needs no sudo\n", u.Username)
	}
	return nil
}

func systemdSystemUnit(self string, base amarit.Base, u *user.User) string {
	return fmt.Sprintf(`[Unit]
Description=amarit daemon for %s
After=network.target

[Service]
User=%s
Environment=HOME=%s
Environment=AMARIT_HOME=%s
ExecStart=%s daemon
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
`, u.Username, u.Username, u.HomeDir, base, self)
}

func installSystemdUser(self string, base amarit.Base) error {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body := fmt.Sprintf(`[Unit]
Description=amarit daemon

[Service]
Environment=AMARIT_HOME=%s
ExecStart=%s daemon
Restart=always
RestartSec=2

[Install]
WantedBy=default.target
`, base, self)
	if err := os.WriteFile(filepath.Join(dir, "amarit.service"), []byte(body), 0o644); err != nil {
		return err
	}
	signalDaemon(base)
	if err := runAll([]string{"systemctl", "--user", "daemon-reload"}, []string{"systemctl", "--user", "enable", "--now", "amarit"}); err != nil {
		return err
	}
	if u, err := user.Current(); err == nil {
		if exec.Command("loginctl", "enable-linger", u.Username).Run() == nil {
			fmt.Println("lingering enabled: the daemon survives logout and starts at boot")
		} else {
			fmt.Printf("could not enable lingering; without it the daemon stops at logout: loginctl enable-linger %s\n", u.Username)
		}
	}
	fmt.Printf("installed amarit.service (systemd user unit); units in %s\n", base)
	return nil
}

// runAll runs each command in turn and stops at the first that fails, with
// its output in the error.
func runAll(cmds ...[]string) error {
	for _, c := range cmds {
		if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %v: %s", strings.Join(c, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// plistFor writes the daemon's job. launchd gives services 256 open files;
// the soft limit is raised so units inherit a usable default and their own
// "limits" can go higher still.
func plistFor(jobLabel, self string, base amarit.Base, userName string) string {
	userKey := ""
	if userName != "" {
		userKey = "\t<key>UserName</key>\n\t<string>" + userName + "</string>\n"
	}
	home := filepath.Dir(string(base))
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
%s	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>daemon</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>HOME</key>
		<string>%s</string>
		<key>AMARIT_HOME</key>
		<string>%s</string>
		<key>PATH</key>
		<string>%s/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
	</dict>
	<key>SoftResourceLimits</key>
	<dict>
		<key>NumberOfFiles</key>
		<integer>65536</integer>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>5</integer>
	<key>StandardOutPath</key>
	<string>%s/daemon.log</string>
	<key>StandardErrorPath</key>
	<string>%s/daemon.log</string>
</dict>
</plist>
`, jobLabel, userKey, self, home, base, home, base, base)
}

// startDetached is the floor: a daemon with no supervisor of its own.
func startDetached(self string, base amarit.Base) error {
	if pid := base.DaemonPID(); pid != 0 {
		fmt.Printf("daemon already running (pid %d)\n", pid)
		return nil
	}
	if err := os.MkdirAll(string(base), 0o755); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(string(base), "daemon.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(self, "daemon")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.Env = append(os.Environ(), "AMARIT_HOME="+string(base))
	cmd.SysProcAttr = detachAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	fmt.Printf("daemon started detached (pid %d); units in %s\n", cmd.Process.Pid, base)
	return nil
}

// uninstall removes the daemon this account installed. As root it removes
// the system one: the sudo user's, or root's own when nobody ran sudo, and
// never the other.
func uninstall(args []string) error {
	if os.Geteuid() == 0 && (runtime.GOOS == "darwin" || runtime.GOOS == "linux") {
		return uninstallSystem()
	}
	base := amarit.DefaultBase()
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("launchctl", "bootout", "gui/"+uid()+"/"+label).Run()
		_ = os.Remove(filepath.Join(home, "Library", "LaunchAgents", label+".plist"))
	case "linux":
		_ = exec.Command("systemctl", "--user", "disable", "--now", "amarit").Run()
		_ = os.Remove(filepath.Join(home, ".config", "systemd", "user", "amarit.service"))
	}
	stopDaemon(base)
	return nil
}

func uninstallSystem() error {
	u, err := systemAccount()
	if err != nil {
		return err
	}
	base := amarit.Base(filepath.Join(u.HomeDir, ".amarit"))
	switch runtime.GOOS {
	case "darwin":
		lbl := systemLabel(u)
		_ = exec.Command("launchctl", "bootout", "system/"+lbl).Run()
		_ = os.Remove("/Library/LaunchDaemons/" + lbl + ".plist")
	case "linux":
		unit := systemdUnit(u)
		_ = exec.Command("systemctl", "disable", "--now", unit).Run()
		_ = os.Remove("/etc/systemd/system/" + unit + ".service")
		_ = exec.Command("systemctl", "daemon-reload").Run()
	}
	stopDaemon(base)
	return nil
}

func stopDaemon(base amarit.Base) {
	signalDaemon(base)
	fmt.Println("daemon removed; units it started keep running until stopped by hand, their files stay in", base)
}

// signalDaemon stops whatever daemon holds base. Before an install it is a
// detached one (`amarit run` starts one when none is there), which would
// otherwise keep the base and leave the service's daemon exiting "already
// running" in a loop; the new daemon adopts its units.
func signalDaemon(base amarit.Base) {
	if pid := base.DaemonPID(); pid != 0 {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
	}
}

// run registers a binary as a unit and makes sure a daemon is there to run it.
func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	name := fs.String("name", "", "unit name (default: binary name plus its first flag)")
	restart := fs.String("restart", "always", "always, on-failure or never")
	dir := fs.String("dir", "", "working directory")
	envFile := fs.String("env-file", "", "file of KEY=VALUE lines sourced at start")
	instances := fs.Int("instances", 0, "run N copies, named <name>@1..N")
	force := fs.Bool("force", false, "add the program even if another supervisor already runs it")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: amarit run [-name N] [-instances N] [-restart always|on-failure|never] [-dir D] [-env-file F] [-force] <binary> [args...]")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return errors.New("a binary is required")
	}
	bin, err := exec.LookPath(fs.Arg(0))
	if err != nil {
		return err
	}
	if bin, err = filepath.Abs(bin); err != nil {
		return err
	}
	rest := fs.Args()[1:]
	if *name == "" {
		*name = filepath.Base(bin)
		if len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
			*name += "-" + strings.TrimLeft(rest[0], "-")
		}
	}
	if err := guard(bin, rest, *force); err != nil {
		return err
	}
	base := amarit.DefaultBase()
	u := amarit.Unit{Name: *name, Binary: bin, Args: rest, Restart: *restart, Dir: *dir, EnvFile: *envFile, Instances: *instances}
	if err := base.SaveUnit(u); err != nil {
		return err
	}
	fmt.Printf("unit %s: %s %s\n", u.Name, bin, strings.Join(rest, " "))
	if base.DaemonPID() == 0 {
		fmt.Println("no daemon running; starting one detached (run 'amarit install' for a supervised one)")
		self, _ := os.Executable()
		if err := startDetached(self, base); err != nil {
			return err
		}
	}
	for _, n := range u.InstanceNames() {
		if err := waitRunning(base, n); err != nil {
			return err
		}
	}
	return nil
}

func waitRunning(base amarit.Base, name string) error {
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		s, _ := base.Statuses()
		st := s[name]
		if st.State == "running" {
			fmt.Printf("%s running, pid %d\n", name, st.PID)
			return nil
		}
		if st.LastExit != "" {
			return fmt.Errorf("%s: %s (see amarit logs %s)", name, st.LastExit, name)
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("%s did not report running; see amarit logs %s", name, name)
}

func ls(args []string) error {
	base := amarit.DefaultBase()
	units, err := base.Units()
	if err != nil {
		return err
	}
	statuses, _ := base.Statuses()
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if pid := base.DaemonPID(); pid != 0 {
		fmt.Fprintf(w, "daemon\tpid %d\t%s\n", pid, base)
	} else {
		fmt.Fprintf(w, "daemon\tnot running\t%s\n", base)
	}
	fmt.Fprintln(w, "UNIT\tSTATE\tPID\tRESTARTS\tSINCE\tCOMMAND")
	for _, u := range units {
		for i, name := range u.InstanceNames() {
			s := statuses[name]
			state := s.State
			if state == "" {
				state = "pending"
			}
			if (u.Enabled != nil && !*u.Enabled) || base.Stopped(name) {
				state = "stopped"
			}
			pid, since := "", ""
			if s.PID != 0 {
				pid, since = fmt.Sprint(s.PID), time.Since(s.Since).Round(time.Second).String()
			}
			args := strings.Join(u.Args, " ")
			if u.Instances > 0 {
				args = strings.ReplaceAll(args, "{instance}", fmt.Sprint(i+1))
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s %s\n", name, state, pid, s.Restarts, since, filepath.Base(u.Binary), args)
		}
	}
	return w.Flush()
}

// unitFor finds the unit a name or <name>@<i> belongs to.
func unitFor(base amarit.Base, name string) (amarit.Unit, error) {
	units, err := base.Units()
	if err != nil {
		return amarit.Unit{}, err
	}
	for _, u := range units {
		if u.Name == name || slices.Contains(u.InstanceNames(), name) {
			return u, nil
		}
	}
	return amarit.Unit{}, fmt.Errorf("no unit named %s", name)
}

// instanceNames expands a unit name to its instances; <name>@<i> stays as
// it is.
func instanceNames(base amarit.Base, name string) ([]string, error) {
	u, err := unitFor(base, name)
	if err != nil {
		return nil, err
	}
	if u.Name == name {
		return u.InstanceNames(), nil
	}
	return []string{name}, nil
}

// start re-enables a unit or instance, with the same guard as run.
func start(args []string) error {
	args, force := takeFlag(args, "force")
	if len(args) != 1 {
		return errors.New("usage: amarit start [-force] <unit>[@<i>]")
	}
	base := amarit.DefaultBase()
	u, err := unitFor(base, args[0])
	if err != nil {
		return err
	}
	if err := guard(u.Binary, u.Args, force); err != nil {
		return err
	}
	return base.Enable(args[0], true)
}

func logs(args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	follow := fs.Bool("f", false, "follow")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: amarit logs [-f] <unit>[@<i>]")
	}
	base := amarit.DefaultBase()
	var files []string
	if isJob(fs.Arg(0)) {
		p, err := jobLogPath(fs.Arg(0))
		if err != nil {
			return err
		}
		files = []string{p}
	} else {
		names, err := instanceNames(base, fs.Arg(0))
		if err != nil {
			return err
		}
		for _, n := range names {
			files = append(files, filepath.Join(string(base), "logs", n+".log"))
		}
	}
	tailArgs := []string{"-n", "50"}
	if *follow {
		tailArgs = append(tailArgs, "-f")
	}
	tailArgs = append(tailArgs, files...)
	tail := exec.Command("tail", tailArgs...)
	tail.Stdout, tail.Stderr = os.Stdout, os.Stderr
	return tail.Run()
}
