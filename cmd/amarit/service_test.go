package main

import (
	"os/user"
	"strings"
	"testing"

	"github.com/debkosh/amarit"
)

func TestSystemAccount(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	for _, sudoUser := range []string{"", "root"} {
		t.Setenv("SUDO_USER", sudoUser)
		u, err := systemAccount()
		if err != nil {
			t.Fatal(err)
		}
		if u.Uid != "0" || systemLabel(u) != rootLabel || systemdUnit(u) != "amarit-"+u.Username {
			t.Fatalf("SUDO_USER=%q: got uid %s, label %s, unit %s; want root's", sudoUser, u.Uid, systemLabel(u), systemdUnit(u))
		}
	}
	if me.Uid == "0" {
		return
	}
	t.Setenv("SUDO_USER", me.Username)
	u, err := systemAccount()
	if err != nil {
		t.Fatal(err)
	}
	if u.Uid != me.Uid || systemLabel(u) != label || systemdUnit(u) != "amarit-"+me.Username {
		t.Fatalf("SUDO_USER=%s: got uid %s, label %s, unit %s", me.Username, u.Uid, systemLabel(u), systemdUnit(u))
	}
}

func TestPlistFor(t *testing.T) {
	root := plistFor(rootLabel, "/usr/local/bin/amarit", "/var/root/.amarit", "root")
	for _, want := range []string{
		"<string>com.amarit.daemon.root</string>",
		"<key>UserName</key>\n\t<string>root</string>",
		"<key>HOME</key>\n\t\t<string>/var/root</string>",
		"<key>AMARIT_HOME</key>\n\t\t<string>/var/root/.amarit</string>",
		"<string>/var/root/.amarit/daemon.log</string>",
	} {
		if !strings.Contains(root, want) {
			t.Errorf("root plist lacks %q:\n%s", want, root)
		}
	}
	agent := plistFor(label, "/Users/a/go/bin/amarit", "/Users/a/.amarit", "")
	if !strings.Contains(agent, "<string>com.amarit.daemon</string>") || strings.Contains(agent, "UserName") {
		t.Errorf("LaunchAgent plist:\n%s", agent)
	}
}

func TestSystemdSystemUnit(t *testing.T) {
	u := &user.User{Uid: "0", Username: "root", HomeDir: "/root"}
	got := systemdSystemUnit("/usr/local/bin/amarit", amarit.Base("/root/.amarit"), u)
	for _, want := range []string{"User=root\n", "Environment=HOME=/root\n", "Environment=AMARIT_HOME=/root/.amarit\n", "ExecStart=/usr/local/bin/amarit daemon\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("unit lacks %q:\n%s", want, got)
		}
	}
}
