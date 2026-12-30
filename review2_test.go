package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBtrfsMissingDriveWithoutCounts(t *testing.T) {
	b := newBox(t)
	b.only("pools")
	b.write(mountsFile, "/dev/sda /mnt/fast btrfs rw 0 0\n")
	b.cmd["btrfs filesystem show"] = answerOf{out: fsShow + "\t*** Some devices missing\n"}
	b.cmd["btrfs device stats /mnt/fast"] = answerOf{code: 1}
	b.expect(b.round(), "alert|Btrfs pool fast misses a drive")
}

// The temperature bit alone also makes smartctl say "not passed".
func TestNVMeTemperatureIsNoFault(t *testing.T) {
	b := diskBox(t)
	nvme := func(bits string) answerOf {
		return answerOf{code: 8, out: `{"smart_status":{"passed":false},"nvme_smart_health_information_log":{"critical_warning":` + bits + `,"media_errors":0}}`}
	}
	b.cmd["smartctl -n standby -j -H -A /dev/nvme0n1"] = nvme("2")
	b.expect(b.round())
	b.cmd["smartctl -n standby -j -H -A /dev/nvme0n1"] = nvme("4") // control: another bit is told
	got := b.round()
	b.expect(got, "lost reliability")
	if strings.Contains(got[0], "health test") {
		t.Error("said twice:", got[0])
	}
}

// smartctl ends with 2 both for a sleeping disk and for one it cannot open.
func TestDiskThatCannotBeOpened(t *testing.T) {
	b := diskBox(t)
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: asleep, code: 2}
	for range 4 {
		b.expect(b.round())
	}
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{code: 2, out: `{"smartctl":{"messages":[{"string":"Smartctl open device: /dev/sda [SAT] failed: No medium found"}]}}`}
	for range 4 {
		b.expect(b.round()) // an empty card reader
	}
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{code: 2, out: `{"smartctl":{"messages":[{"string":"Smartctl open device: /dev/sda failed: Input/output error"}]}}`}
	b.expect(b.round())
	b.expect(b.round())
	b.expect(b.round(), "Disk health could not be checked")
}

// A link is followed by its text, so that nothing on a pool is looked at.
func TestNotThereFollowsLinksWithoutLooking(t *testing.T) {
	was, box := deviceOf, sysRoot
	defer func() { deviceOf, sysRoot = was, box }()
	sysRoot = t.TempDir()
	p := func(n string) string { return filepath.Join(sysRoot, n) }
	for _, d := range []string{"usr/bin", "root", "mnt/tank/deep"} {
		if err := os.MkdirAll(p(d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"bin": "usr/bin", "root/job": "/mnt/tank/deep/job.sh", "root/rel": "../mnt/tank/deep", "root/loop": "loop"} {
		if err := os.Symlink(to, p(link)); err != nil {
			t.Fatal(err)
		}
	}
	var looked []string
	deviceOf = func(path string) (uint64, error) {
		looked = append(looked, strings.TrimPrefix(path, sysRoot))
		if _, err := os.Stat(path); err != nil {
			return 0, fs.ErrNotExist
		}
		if strings.HasPrefix(path, p("mnt/tank")) {
			return 3, nil
		}
		return 1, nil
	}
	for _, path := range []string{"/root/job", "/root/rel/job.sh", "/root/loop"} {
		if notThere(path) {
			t.Error("said to be missing:", path)
		}
	}
	for _, l := range looked {
		if strings.HasPrefix(l, "/mnt/tank/") || strings.HasPrefix(l, "/root/job") || strings.HasPrefix(l, "/root/rel") {
			t.Error("looked at", l)
		}
	}
	if !notThere("/bin/nothing") {
		t.Error("control: a missing program behind a linked folder is not seen")
	}
}

// A memory folder that turns out to be the root file system takes its old finding with it.
func TestTmpOnTheRootSystem(t *testing.T) {
	b := newBox(t)
	b.only("space")
	tmpDevice := uint64(2)
	statfs = func(path string) (fsUse, error) {
		switch path {
		case tmpDir:
			return fsUse{size: 10 * gib, free: 100 * mib, device: tmpDevice}, nil
		}
		return fsUse{size: 30 * gib, free: 20 * gib, device: 1}, nil
	}
	b.expect(b.round(), "/tmp is nearly full")
	tmpDevice = 1
	b.expect(b.round())
	if b.item("space:tmp") != nil {
		t.Error("the old finding stays")
	}
}

// With one list unreadable, what it said may not be replaced by the milder
// words of the other list.
func TestPluginUnreadableListKeepsTheWorse(t *testing.T) {
	b := listBox(t)
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.publish(mosList, 1, entry(map[string]any{"state": "rogue"}))
	b.publish(ownList, 1, entry(map[string]any{"state": "outdated", "reason": "Old."}))
	b.checks(2)
	before := b.item("plugin_list:thing")
	if before == nil || before.Level != levelError {
		t.Fatal(before)
	}
	b.write(copyPath(mosList), "{damaged")
	b.checks(2)
	after := b.item("plugin_list:thing")
	if after == nil || after.Level != levelError || after.Title != before.Title || after.Happened != before.Happened {
		t.Fatalf("%+v", after)
	}
}
