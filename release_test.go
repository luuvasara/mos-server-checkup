package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestDefaultsAndSavedSettings(t *testing.T) {
	was := pluginDir
	t.Cleanup(func() { pluginDir = was })
	pluginDir = t.TempDir()
	file := filepath.Join(pluginDir, "settings.json")
	// no file: the documented defaults
	got, err := readSettings()
	want := Settings{Enabled: true, Interval: 10, Disks: true, Pools: true, Fill: 90, Containers: true, Jobs: true, UPS: true,
		Space: true, Configuration: true, NoticesMOS: true, NoticesOwn: true, Ignore: []string{}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("without a settings file: %+v %v", got, err)
	}
	save(t, file, `{"enabled":false,"fill_percent":75}`)
	got, err = readSettings()
	if err != nil || reflect.DeepEqual(got, want) {
		t.Fatalf("control: the person's settings are not read: %+v %v", got, err)
	}
}

// The defaults are in the program: the repository has no settings.json, a file here could
// replace saved settings.
func noSettingsFile(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("settings.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("no settings.json in the repository: %v", err)
	}
}

// save writes a person's settings.
func save(t *testing.T, file, mine string) {
	t.Helper()
	noSettingsFile(t)
	if err := os.WriteFile(file, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
}

// homepage, support and author are written once, in the listing; the page's build adds them
// to the manifest.
func TestListingFieldsOnce(t *testing.T) {
	read := func(file string) string {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var listing struct{ Homepage, Support, Author string }
	if err := json.Unmarshal([]byte(read("plugins/server-checkup.json")), &listing); err != nil {
		t.Fatal(err)
	}
	if listing.Homepage == "" || listing.Support == "" || listing.Author == "" {
		t.Fatalf("the listing lacks one of them: %+v", listing)
	}
	if twice := regexp.MustCompile(`(?m)^\s*(homepage|author|support|donate):`).FindString(read("page/plugin.config.js")); twice != "" {
		t.Fatal("also written in page/plugin.config.js:", twice)
	}
	if !strings.Contains(read("page/vite.config.js"), "plugins/${config.name}.json") {
		t.Fatal("the build does not read the listing")
	}
}

// hookCalls runs one of the functions MOS calls, with a stand-in for the program, and says
// with which words it was called.
func hookCalls(t *testing.T, hook string) string {
	t.Helper()
	b, err := os.ReadFile("functions")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	script := "record() { echo \"$*\" >>\"$LOG\"; }\n" + strings.ReplaceAll(string(b), "/usr/bin/plugins/mos-server-checkup", "record") + "\n" + hook + "\n"
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "LOG="+log)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v %s", hook, err, out)
	}
	said, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("%s called nothing: %v", hook, err)
	}
	return strings.Join(strings.Fields(string(said)), " ")
}

// install also runs over a running plugin: the program of the version before must not stay.
func TestInstallReplacesTheRunningProgram(t *testing.T) {
	for _, hook := range []string{"install", "plugin_update"} {
		if got := hookCalls(t, hook); got != "stop-guard schedule" {
			t.Fatalf("%s called: %s", hook, got)
		}
	}
}
