package main

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/debkosh/amarit"
)

// The daemon repeats amarit.json in code because embed cannot reach the
// repository root; this is what keeps the copy honest. Anything the root
// file says that the daemon does not (a key, an interval) fails it too.
func TestSelfConfigMatchesProjectFile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "amarit.json"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := amarit.ParseProjectConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	got.Release, got.Service = nil, nil // the release side; the binary does not carry them
	want := amarit.ProjectConfig{Project: selfProject, Releases: selfReleases, AutoUpdate: selfAutoUpdate}
	if !reflect.DeepEqual(*got, want) {
		t.Fatalf("amarit.json says %+v, cmd/amarit says %+v", *got, want)
	}
}

// The stamp must name the linker variables the library actually reads; a
// wrong name builds fine and leaves the binary with no configuration.
func TestStampNamesTheLibraryVariables(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "amarit.json")
	os.WriteFile(cfg, []byte(`{"project":"demo","releases":"releases.json"}`), 0o644)
	out := filepath.Join(dir, "out")
	f, _ := os.Create(out)
	stdout := os.Stdout
	os.Stdout = f
	err := stamp([]string{"-config", cfg, "-version", "v1.2.3"})
	os.Stdout = stdout
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	for _, path := range []string{"github.com/debkosh/amarit", "github.com/sudiptadeb/amarit"} {
		if !strings.Contains(string(got), "-X "+path+".stampedProject=") || !strings.Contains(string(got), "-X "+path+".stampedVersion=1.2.3") {
			t.Fatalf("stamp left out %s: %q", path, got)
		}
	}
}

// The android target has no arch, carries the versionCode CI passes in,
// and a rolling channel names its asset by a fixed name with the run's
// -asset and -url; -prune forgets the build the run's channel leaves.
func TestReleaseAndroid(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "amarit.json")
	os.WriteFile(cfg, []byte(`{"project":"app","releases":"https://h/releases/download/latest/releases.json",
		"release":{"targets":["android"],"asset":"app-v{version}.apk","url":"https://h/releases/download/v{version}/{asset}"}}`), 0o644)
	dist := filepath.Join(dir, "dist")
	os.MkdirAll(dist, 0o755)
	os.WriteFile(filepath.Join(dist, "app-v0.2.1.apk"), []byte("stable"), 0o644)
	os.WriteFile(filepath.Join(dist, "app-latest.apk"), []byte("rolling"), 0o644)
	out := filepath.Join(dist, "releases.json")

	if err := release([]string{"-config", cfg, "-version", "v0.2.1", "-dist", dist, "-out", out}); err == nil {
		t.Fatal("android without -version-code must be refused")
	}
	if err := release([]string{"-config", cfg, "-version", "v0.2.1", "-version-code", "3", "-dist", dist, "-out", out}); err != nil {
		t.Fatal(err)
	}
	args := []string{"-config", cfg, "-version", "0.2.1+gabc1234", "-version-code", "3", "-channel", "latest",
		"-asset", "app-latest.apk", "-url", "https://h/releases/download/latest/{asset}", "-dist", dist, "-out", out}
	// The channel's first build has nothing to prune.
	if err := release(append(args, "-prune")); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	m, err := amarit.ParseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	v, _, a, ok := m.Lookup("stable", "android")
	if !ok || v != "0.2.1" || a.VersionCode != 3 || a.URL != "https://h/releases/download/v0.2.1/app-v0.2.1.apk" || a.Size != 6 {
		t.Fatalf("stable/android = %s %+v %v", v, a, ok)
	}
	v, _, a, ok = m.Lookup("latest", "android")
	if !ok || v != "0.2.1+gabc1234" || a.VersionCode != 3 || a.URL != "https://h/releases/download/latest/app-latest.apk" || a.Size != 7 {
		t.Fatalf("latest/android = %s %+v %v", v, a, ok)
	}

	// A second rolling build with -prune: the one it replaces goes. An old
	// stable release no channel points at any more is stable's to keep.
	os.WriteFile(filepath.Join(dist, "app-v0.2.2.apk"), []byte("stable2"), 0o644)
	if err := release([]string{"-config", cfg, "-version", "v0.2.2", "-version-code", "4", "-dist", dist, "-out", out}); err != nil {
		t.Fatal(err)
	}
	args[3] = "0.2.1+gdef5678"
	if err := release(append(args, "-prune")); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(out)
	m, _ = amarit.ParseManifest(raw)
	if _, ok := m.Releases["0.2.1+gabc1234"]; ok {
		t.Fatal("-prune must drop the release the channel left")
	}
	if _, ok := m.Releases["0.2.1"]; !ok || m.Channels["latest"] != "0.2.1+gdef5678" || m.Channels["stable"] != "0.2.2" {
		t.Fatalf("after prune: %+v %v", m.Channels, slices.Collect(maps.Keys(m.Releases)))
	}

	// Pointing the channel at a version another channel holds drops nothing of it.
	if err := release([]string{"-config", cfg, "-version", "v0.2.2", "-version-code", "4", "-channel", "latest", "-dist", dist, "-out", out, "-prune"}); err != nil {
		t.Fatal(err)
	}
	if err := release([]string{"-config", cfg, "-version", "0.2.3-dev.1", "-version-code", "5", "-channel", "latest",
		"-asset", "app-latest.apk", "-dist", dist, "-out", out, "-prune"}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(out)
	m, _ = amarit.ParseManifest(raw)
	if _, ok := m.Releases["0.2.2"]; !ok {
		t.Fatal("-prune on latest must keep the release stable points at")
	}
	if _, ok := m.Releases["0.2.1"]; !ok {
		t.Fatal("the old stable release must stay")
	}
}

// -target releases one platform of a version; a later run for another
// target of the same version keeps the first one's asset.
func TestReleaseOneTargetAtATime(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "amarit.json")
	os.WriteFile(cfg, []byte(`{"project":"app","releases":"https://h/releases.json",
		"release":{"targets":["darwin/arm64","android"],"asset":"app-{version}-{os}-{arch}.zip"}}`), 0o644)
	dist := filepath.Join(dir, "dist")
	os.MkdirAll(dist, 0o755)
	os.WriteFile(filepath.Join(dist, "app-1.0.0-android-.zip"), []byte("apk"), 0o644)
	out := filepath.Join(dist, "releases.json")
	base := []string{"-config", cfg, "-version", "1.0.0", "-dist", dist, "-out", out, "-channel", "dev"}

	if err := release(append(base, "-target", "linux/amd64")); err == nil {
		t.Fatal("a target outside release.targets must be refused")
	}
	if err := release(base); err == nil {
		t.Fatal("without -target every target's file is needed")
	}
	if err := release(append(base, "-target", "android", "-version-code", "7", "-notes", "Faster start\nFewer crashes\n")); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	m, _ := amarit.ParseManifest(raw)
	if _, _, _, ok := m.Lookup("dev", "darwin/arm64"); ok {
		t.Fatal("darwin/arm64 was not released yet")
	}
	if v, _, a, ok := m.Lookup("dev", "android"); !ok || v != "1.0.0" || a.VersionCode != 7 {
		t.Fatalf("dev/android = %s %+v %v", v, a, ok)
	}

	// The Mac's run needs no -version-code: android is not among its targets.
	os.WriteFile(filepath.Join(dist, "app-1.0.0-darwin-arm64.zip"), []byte("mac"), 0o644)
	if err := release(append(base, "-target", "darwin/arm64")); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(out)
	m, _ = amarit.ParseManifest(raw)
	if _, _, a, ok := m.Lookup("dev", "darwin/arm64"); !ok || a.Size != 3 {
		t.Fatalf("dev/darwin = %+v %v", a, ok)
	}
	if _, _, a, ok := m.Lookup("dev", "android"); !ok || a.VersionCode != 7 || a.Size != 3 {
		t.Fatalf("the android asset must stay: %+v %v", a, ok)
	}
	if n := m.Releases["1.0.0"].Notes; n != "Faster start\nFewer crashes" {
		t.Fatalf("the notes must stay: %q", n)
	}
}
