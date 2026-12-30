package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// box is a made-up server: files in a temporary folder, programs that answer from a map.
type box struct {
	t      *testing.T
	dir    string
	cmd    map[string]answerOf // by the first words of the command line
	sent   []string            // priority|title|message
	refuse bool
	calls  []string
	up     time.Duration
	web    *web // what the network answers; nothing is published unless a test says so
}

type answerOf struct {
	out  string
	code int
	err  error
}

func newBox(t *testing.T) *box {
	b := &box{t: t, dir: t.TempDir(), cmd: map[string]answerOf{}, up: 48 * time.Hour}
	p := func(n string) string { return filepath.Join(b.dir, n) }
	keep := []*string{&pluginDir, &runDir, &ownLog, &cronLogFile, &cronFile, &cronUpdate, &socket, &poolsFile, &dockerConf, &autostarts, &nutConf, &mountsFile, &procDir, &bootDir, &rootDir, &tmpDir, &memInfo, &arcStats}
	old := []string{}
	for _, k := range keep {
		old = append(old, *k)
	}
	oldRun, oldNotify, oldUp, oldAlive, oldGuard, oldStatfs := run, notify, uptime, alive, startGuard, statfs
	oldRoot, oldSync, oldTransport := sysRoot, synchronised, transport
	b.web = &web{pages: map[string]page{}}
	transport = b.web
	t.Cleanup(func() {
		for i, k := range keep {
			*k = old[i]
		}
		run, notify, uptime, alive, startGuard, statfs = oldRun, oldNotify, oldUp, oldAlive, oldGuard, oldStatfs
		sysRoot, synchronised, transport = oldRoot, oldSync, oldTransport
	})
	pluginDir, runDir, ownLog, cronLogFile = p("plugin"), p("run"), p("own.log"), p("cron")
	cronFile, cronUpdate, socket, poolsFile = p("config/cron.json"), "true", p("sock"), p("config/pools.json")
	dockerConf, autostarts, nutConf = p("config/docker.json"), p("containers"), p("config/nut.json")
	mountsFile, procDir = p("mounts"), p("proc")
	b.write(mountsFile, "rootfs / rootfs rw 0 0\n")
	// the rules see the made-up server only
	sysRoot, synchronised = b.dir, func() (bool, error) { return true, nil }
	// plenty of room everywhere
	bootDir, rootDir, tmpDir, memInfo, arcStats = p("boot"), "/", "/tmp", p("meminfo"), p("arcstats")
	statfs = func(string) (fsUse, error) { return fsUse{size: 30 * gib, free: 20 * gib, device: 1}, nil }
	b.write(memInfo, "MemTotal:       32505856 kB\nMemAvailable:   20866662 kB\n")
	b.write(cronLogFile, "")
	run = func(_ context.Context, name string, args ...string) ([]byte, int, error) {
		line := strings.TrimSpace(name + " " + strings.Join(args, " "))
		b.calls = append(b.calls, line)
		best := ""
		for k := range b.cmd {
			if (line == k || strings.HasPrefix(line, k+" ")) && len(k) > len(best) {
				best = k
			}
		}
		if best == "" {
			return nil, -1, exec.ErrNotFound
		}
		a := b.cmd[best]
		return []byte(a.out), a.code, a.err
	}
	notify = func(title, message, priority string) error {
		if b.refuse {
			return errors.New("notification not sent")
		}
		b.sent = append(b.sent, priority+"|"+title+"|"+message)
		return nil
	}
	uptime = func() time.Duration { return b.up }
	alive = func(int) bool { return false }
	startGuard = func() error { return nil }
	b.settings(func(s *Settings) { *s = DefaultSettings() })
	return b
}

func (b *box) write(path, text string) {
	b.t.Helper()
	if !filepath.IsAbs(path) {
		path = filepath.Join(b.dir, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) settings(change func(*Settings)) {
	b.t.Helper()
	s, _ := readSettings()
	change(&s)
	j, err := json.Marshal(s)
	if err != nil {
		b.t.Fatal(err)
	}
	b.write(filepath.Join(pluginDir, "settings.json"), string(j))
}

// only switches every check off but the one named.
func (b *box) only(name string) {
	b.settings(func(s *Settings) {
		*s = DefaultSettings()
		s.Disks, s.Pools, s.Containers, s.Jobs, s.UPS = name == "disks", name == "pools", name == "containers", name == "jobs", name == "ups"
		s.Space, s.Configuration = name == "space", name == "configuration"
	})
}

// round runs one check and returns what it sent.
func (b *box) round() []string {
	b.t.Helper()
	b.sent = nil
	if err := check(context.Background(), io.Discard, false); err != nil && !b.refuse {
		b.t.Log(err)
	}
	return b.sent
}

func (b *box) expect(got []string, want ...string) {
	b.t.Helper()
	if len(got) != len(want) {
		b.t.Fatalf("sent %d messages, want %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			b.t.Fatalf("message %q lacks %q", got[i], want[i])
		}
	}
}

const lsblkTwo = `{"blockdevices":[{"name":"sda","type":"disk","serial":"S1","model":"Acme 4TB"},{"name":"nvme0n1","type":"disk","serial":"N1","model":"Acme NVMe"},{"name":"zram0","type":"disk","serial":null,"model":null},{"name":"sr0","type":"rom","serial":"x","model":"cd"}]}`
const sdaGood = `{"smartctl":{},"smart_status":{"passed":true}}`
const sdaBad = `{"smartctl":{},"smart_status":{"passed":false}}`
const asleep = `{"smartctl":{"messages":[{"string":"Device is in STANDBY mode, exit(2)"}]}}`
const nvmeGood = `{"smart_status":{"passed":true},"nvme_smart_health_information_log":{"critical_warning":0,"media_errors":0}}`

func diskBox(t *testing.T) *box {
	b := newBox(t)
	b.only("disks")
	b.cmd["lsblk"] = answerOf{out: lsblkTwo}
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: sdaGood}
	b.cmd["smartctl -n standby -j -H -A /dev/nvme0n1"] = answerOf{out: nvmeGood}
	return b
}

func TestFailingDisk(t *testing.T) {
	b := diskBox(t)
	b.expect(b.round()) // control: healthy disks say nothing
	for _, c := range b.calls {
		if strings.HasPrefix(c, "smartctl") && !strings.Contains(c, "-n standby") {
			t.Fatal("a disk may be woken:", c)
		}
		if strings.Contains(c, "zram") || strings.Contains(c, "sr0") {
			t.Fatal("not a disk:", c)
		}
	}
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: sdaBad, code: 8}
	b.expect(b.round(), "alert|Disk Acme 4TB S1 needs attention|Acme 4TB S1")
	b.expect(b.round()) // not again
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: asleep, code: 2}
	b.expect(b.round()) // asleep: neither well nor gone
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: sdaGood}
	b.expect(b.round(), "normal|Well again: Disk Acme 4TB S1 needs attention")
}

func TestDiskRemovedAndErrors(t *testing.T) {
	b := diskBox(t)
	b.cmd["smartctl -n standby -j -H -A /dev/nvme0n1"] = answerOf{out: `{"smart_status":{"passed":false},"nvme_smart_health_information_log":{"critical_warning":2,"media_errors":0}}`}
	b.expect(b.round()) // the temperature bit is MOS's
	b.cmd["smartctl -n standby -j -H -A /dev/nvme0n1"] = answerOf{out: `{"smart_status":{"passed":true},"nvme_smart_health_information_log":{"critical_warning":8,"media_errors":3}}`}
	b.expect(b.round(), "read-only; 3 media error(s)")
	b.cmd["lsblk"] = answerOf{out: `{"blockdevices":[{"name":"sda","type":"disk","serial":"S1","model":"Acme 4TB"}]}`}
	b.expect(b.round(), "No longer there: Disk Acme NVMe N1")
	// A smartctl that cannot run is said after three checks, not as a disk's fault.
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{err: errors.New("smartctl gave no answer within 30 seconds")}
	b.expect(b.round())
	// on the page from the first failure, so that it never looks all well; not told yet
	var page bytes.Buffer
	if err := status(&page); err != nil || !strings.Contains(page.String(), `"check:disk"`) || !strings.Contains(page.String(), `"pending":true`) || strings.Contains(page.String(), "Could not check") {
		t.Fatal("a failed check is not shown as one:", err, page.String())
	}
	b.expect(b.round())
	b.expect(b.round(), "Disk health could not be checked")
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: sdaGood}
	b.expect(b.round(), "Well again: Disk health could not be checked")
}

// A virtual disk or USB stick that cannot be asked is no fault; any other open failure is.
func TestNoSMART(t *testing.T) {
	b := diskBox(t)
	for _, msg := range []string{"/dev/sda: Unable to detect device type", "/dev/sda: Unknown USB bridge [0x0781:0x5583 (0x100)]"} {
		b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{code: 1, out: `{"smartctl":{"messages":[{"string":"` + msg + `"}]}}`}
		for range 4 {
			b.expect(b.round())
		}
	}
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{code: 1, out: `{"smartctl":{"messages":[{"string":"something else"}]}}`} // control
	b.expect(b.round())
	b.expect(b.round())
	b.expect(b.round(), "Disk health could not be checked")
}

func zstatus(pool, state, counts, errs string) string {
	return "  pool: " + pool + "\n state: " + state + "\nconfig:\n\n\tNAME        STATE     READ WRITE CKSUM\n\t" + pool + "        " + state + "       0     0     0\n\t  sda       " + state + "       " + counts + "\n\nerrors: " + errs + "\n"
}

func zfsBox(t *testing.T) *box {
	b := newBox(t)
	b.only("pools")
	b.settings(func(s *Settings) { s.Fill = 0 })
	b.cmd["zpool list"] = answerOf{out: "tank\tONLINE\t40\n"}
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     0", "No known data errors")}
	return b
}

func TestZFS(t *testing.T) {
	b := zfsBox(t)
	b.expect(b.round()) // control
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     7", "No known data errors")}
	b.expect(b.round(), "warning|ZFS pool tank has errors|Pool tank is ONLINE with 7")
	b.expect(b.round())
	b.cmd["zpool list"] = answerOf{out: "tank\tDEGRADED\t40\n"}
	b.expect(b.round(), "alert|ZFS pool tank is degraded")
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "DEGRADED", "0     0     7", "3 data errors, use '-v' for a list")}
	b.expect(b.round(), "Some files are damaged")
	b.cmd["zpool list"] = answerOf{out: "tank\tONLINE\t40\n"}
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     0", "No known data errors")}
	b.expect(b.round(), "Well again: ZFS pool tank")
}

func TestZFSGone(t *testing.T) {
	b := zfsBox(t)
	b.round()
	// zpool failing is not a missing pool.
	b.cmd["zpool list"] = answerOf{code: 1}
	b.expect(b.round())
	b.expect(b.round())
	b.expect(b.round(), "ZFS pools could not be checked")
	b.cmd["zpool list"] = answerOf{out: ""}
	b.expect(b.round(), "Well again: ZFS pools could not be checked")
	b.expect(b.round(), "alert|ZFS pool tank is missing")
	// After a restart, what was told is still known, and nothing is told twice.
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}
	b.expect(b.round())
	b.cmd["zpool list"] = answerOf{out: "tank\tONLINE\t40\n"}
	b.expect(b.round(), "Well again: ZFS pool tank is missing")
}

func TestIgnore(t *testing.T) {
	b := zfsBox(t)
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     7", "No known data errors")}
	b.settings(func(s *Settings) { s.Ignore = []string{"zfs:tank"} })
	b.expect(b.round())
	b.settings(func(s *Settings) { s.Ignore = []string{} })
	b.expect(b.round(), "tank has errors")
}

func TestFill(t *testing.T) {
	b := zfsBox(t)
	b.settings(func(s *Settings) { s.Fill = 90 })
	b.cmd["zpool list"] = answerOf{out: "tank\tONLINE\t89\nown\tONLINE\t99\n"}
	b.write(poolsFile, `[{"name":"own","type":"zfs","automount":false}]`)
	b.expect(b.round()) // below the line; and MOS watches its own pool
	b.cmd["zpool list"] = answerOf{out: "tank\tONLINE\t90\nown\tONLINE\t99\n"}
	b.expect(b.round(), "Pool tank is nearly full")
	b.cmd["zpool list"] = answerOf{out: "tank\tONLINE\t89\nown\tONLINE\t99\n"}
	b.expect(b.round()) // at the line: not yet well
	b.cmd["zpool list"] = answerOf{out: "tank\tONLINE\t70\nown\tONLINE\t99\n"}
	b.expect(b.round(), "Well again: Pool tank is nearly full")
}

const fsShow = "Label: none  uuid: 11111111-2222-3333-4444-555555555555\n\tTotal devices 2 FS bytes used 1.00GiB\n\tdevid    1 size 2.00GiB used 1.00GiB path /dev/sda\n\tdevid    2 size 2.00GiB used 1.00GiB path /dev/sdb\n"
const statsGood = "[/dev/sda].write_io_errs    0\n[/dev/sda].corruption_errs  0\n"

func TestBtrfs(t *testing.T) {
	b := newBox(t)
	b.only("pools")
	b.write(mountsFile, "/dev/sda /mnt/fast btrfs rw 0 0\n/dev/sda /mnt/fast/sub btrfs rw 0 0\n/dev/sdc /var/lib/docker btrfs rw 0 0\n")
	b.cmd["btrfs filesystem show"] = answerOf{out: fsShow}
	b.cmd["btrfs device stats /mnt/fast"] = answerOf{out: statsGood}
	b.expect(b.round())
	b.cmd["btrfs device stats /mnt/fast"] = answerOf{out: "[/dev/sda].write_io_errs    2\n[/dev/sda].corruption_errs  1\n"}
	b.expect(b.round(), "warning|Btrfs pool fast has errors|/mnt/fast has 3")
	b.cmd["btrfs filesystem show"] = answerOf{out: fsShow + "\t*** Some devices missing\n"}
	b.expect(b.round(), "alert|Btrfs pool fast misses a drive")
	b.write(mountsFile, "rootfs / rootfs rw 0 0\n")
	b.expect(b.round()) // not mounted: not well
}

func TestMounted(t *testing.T) {
	b := newBox(t)
	b.only("pools")
	b.write(poolsFile, `[{"name":"my pool","type":"btrfs","automount":true},{"name":"cold","type":"xfs","automount":false}]`)
	b.write(mountsFile, `/dev/sda /mnt/my\040pool xfs rw 0 0`+"\n")
	b.expect(b.round())
	b.expect(b.round())
	b.write(mountsFile, "rootfs / rootfs rw 0 0\n")
	b.up = time.Minute
	b.expect(b.round()) // MOS may still be mounting
	b.expect(b.round())
	b.up = time.Hour
	b.expect(b.round()) // seen once
	b.expect(b.round(), "alert|Pool my pool is not mounted")
	b.write(poolsFile, `[]`)
	b.expect(b.round()) // removed from MOS: nothing to say
}

func inspectOf(status, policy, health string) string {
	h := ""
	if health != "" {
		h = `,"Health":{"Status":"` + health + `"}`
	}
	return `[{"Name":"/web","State":{"Status":"` + status + `","ExitCode":1` + h + `},"HostConfig":{"RestartPolicy":{"Name":"` + policy + `"}}}]`
}

func containerBox(t *testing.T) *box {
	b := newBox(t)
	b.only("containers")
	b.write(dockerConf, `{"enabled":true}`)
	b.cmd["docker ps"] = answerOf{out: "abc\n"}
	b.cmd["docker inspect"] = answerOf{out: inspectOf("running", "unless-stopped", "")}
	return b
}

func TestContainers(t *testing.T) {
	b := containerBox(t)
	b.expect(b.round())
	b.cmd["docker inspect"] = answerOf{out: inspectOf("exited", "unless-stopped", "")}
	b.expect(b.round()) // one look may be an update
	b.expect(b.round(), "Container web is not running")
	b.expect(b.round())
	b.cmd["docker inspect"] = answerOf{out: inspectOf("running", "unless-stopped", "starting")}
	b.expect(b.round()) // starting is not yet well
	b.cmd["docker inspect"] = answerOf{out: inspectOf("running", "unless-stopped", "healthy")}
	b.expect(b.round(), "Well again: Container web")
	b.cmd["docker inspect"] = answerOf{out: inspectOf("running", "no", "unhealthy")}
	b.round()
	b.expect(b.round(), "Container web is unhealthy")
}

func TestContainerNotWanted(t *testing.T) {
	b := containerBox(t)
	b.cmd["docker inspect"] = answerOf{out: inspectOf("exited", "no", "")}
	b.round()
	b.expect(b.round()) // control for the autostart list
	b.write(autostarts, `[{"name":"web","autostart":true}]`)
	b.round()
	b.expect(b.round(), "Container web is not running")
	b.write(autostarts, `[{"name":"web","autostart":false}]`)
	b.expect(b.round())
	s, _ := readState()
	if len(s.Items) != 0 {
		t.Fatal("still listed", s.Items)
	}
}

func TestDockerSilent(t *testing.T) {
	b := containerBox(t)
	b.cmd["docker inspect"] = answerOf{out: inspectOf("exited", "always", "")}
	b.round()
	b.round()
	b.cmd["docker ps"] = answerOf{code: 1}
	b.expect(b.round()) // unknown is not well
	b.round()
	b.expect(b.round(), "Containers could not be checked")
	b.write(dockerConf, `{"enabled":false}`)
	b.expect(b.round(), "Well again: Containers could not be checked")
}

// The lines are cron 3.0pl1-197's, from a Debian trixie container run with -L 5.
func cronLog(pid, command string, failed bool) string {
	s := "2026-12-29T13:15:01.187570+00:00 nas CRON[" + pid + "]: (root) CMD (" + command + ")\n"
	if failed {
		s += "2026-12-29T13:15:01.190887+00:00 nas CRON[3894]: (CRON) error (grandchild #" + pid + " failed with exit status 3)\n"
	}
	return s
}

func (b *box) log(text string) {
	f, err := os.OpenFile(cronLogFile, os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		_, err = f.WriteString(text)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		b.t.Fatal(err)
	}
}

func TestJobs(t *testing.T) {
	b := newBox(t)
	b.only("jobs")
	const secret = "/usr/local/bin/sync.sh --password hunter2 >/dev/null 2>&1"
	b.write(cronFile, `[{"id":"a","name":"Nightly sync","command":"`+secret+`"}]`)
	b.cmd["crontab -l"] = answerOf{out: "# Nightly sync:\n0 3 * * * " + secret + "\n"}
	b.log(cronLog("10", secret, true))
	b.expect(b.round()) // what the log held before the plugin is not news
	b.log(cronLog("11", secret, false))
	b.expect(b.round())
	b.log(cronLog("12", secret, true))
	got := b.round()
	b.expect(got, `Cron job Nightly sync failed|The job "Nightly sync" ended with exit status 3`)
	if strings.Contains(got[0], "hunter2") {
		t.Fatal("the command is in the message")
	}
	b.log(cronLog("13", secret, true))
	b.expect(b.round()) // not for every run
	b.log(cronLog("14", secret, false))
	alive = func(int) bool { return true }
	b.expect(b.round())
	b.expect(b.round()) // still running
	alive = func(int) bool { return false }
	b.expect(b.round(), "Well again: Cron job Nightly sync failed")
}

func TestJobAcrossRestartAndRotation(t *testing.T) {
	b := newBox(t)
	b.only("jobs")
	b.cmd["crontab -l"] = answerOf{out: "@reboot /bin/job \\%d\n"}
	b.round()
	b.log(cronLog("12", "/bin/job %d", true))
	if err := os.Rename(cronLogFile, cronLogFile+".1"); err != nil {
		t.Fatal(err)
	}
	b.write(cronLogFile, "")
	b.expect(b.round(), "Cron job job failed")
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}
	b.write(cronLogFile, "")
	b.expect(b.round())
	b.log(cronLog("20", "/bin/job %d", false))
	b.round()
	b.expect(b.round(), "Well again: Cron job job failed")
}

func TestUPS(t *testing.T) {
	b := newBox(t)
	b.only("ups")
	b.write("proc/1/comm", "init\n")
	ns := func(pid, name string) {
		dir := filepath.Join(b.dir, "proc", pid, "ns")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(dir, "mnt"))
		if err := os.Symlink(name, filepath.Join(dir, "mnt")); err != nil {
			t.Fatal(err)
		}
	}
	for _, pid := range []string{"1", "2", "3"} {
		ns(pid, "mnt:[1]")
	}
	b.expect(b.round()) // no UPS set up
	b.write(nutConf, `{"enabled":true,"mode":"netserver"}`)
	b.write("proc/2/comm", "upsmon\n")
	b.write("proc/3/comm", "upsd\n")
	b.expect(b.round())
	b.write("proc/3/comm", "other\n")
	b.expect(b.round())
	b.expect(b.round(), "upsd is not running")
	b.write("proc/3/comm", "upsd\n")
	b.expect(b.round(), "Well again: UPS monitoring")
	ns("3", "mnt:[2]") // the upsd of a container
	b.expect(b.round())
	b.expect(b.round(), "upsd is not running")
}

func TestPlain(t *testing.T) {
	if got := plain("disk <b>\n\x1b x"); got != "disk  b    x" {
		t.Errorf("got %q", got)
	}
}

func TestNotSentIsTriedAgain(t *testing.T) {
	b := zfsBox(t)
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     7", "No known data errors")}
	b.refuse = true
	b.round()
	b.refuse = false
	b.expect(b.round(), "tank has errors")
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     0", "No known data errors")}
	b.refuse = true
	b.round()
	b.refuse = false
	b.expect(b.round(), "Well again")
}

func TestFlashWrittenOnlyOnChange(t *testing.T) {
	b := zfsBox(t)
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     7", "No known data errors")}
	b.round()
	path := filepath.Join(pluginDir, "state.json")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     6", "No known data errors")}
	b.round()
	st, err := os.Stat(path)
	if err != nil || st.ModTime().After(old.Add(time.Minute)) {
		t.Fatal("written again", err)
	}
}

func TestManyAtOnce(t *testing.T) {
	b := newBox(t)
	b.only("pools")
	b.settings(func(s *Settings) { s.Fill = 90 })
	list := ""
	for _, c := range "abcdefghijk" {
		list += string(c) + "\tONLINE\t95\n"
	}
	b.cmd["zpool list"] = answerOf{out: list}
	b.cmd["zpool status"] = answerOf{out: "errors: No known data errors\n"}
	if n := len(b.round()); n != perCheck {
		t.Fatal(n)
	}
	if n := len(b.round()); n != 3 {
		t.Fatal(n)
	}
}

func TestStopped(t *testing.T) {
	b := newBox(t)
	now := time.Now()
	if err := watch(now.Add(-10*time.Minute), now); err != nil || len(b.sent) != 0 {
		t.Fatal(err, b.sent)
	}
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := watch(now.Add(-time.Hour), now); err != nil {
		t.Fatal(err)
	}
	b.expect(b.sent, "alert|Server Checkup stopped checking")
	b.sent = nil
	if err := watch(now.Add(-time.Hour), now); err != nil || len(b.sent) != 0 {
		t.Fatal("told twice", b.sent)
	}
	b.only("ups")
	b.expect(b.round(), "Server Checkup checks again")
}

func TestCron(t *testing.T) {
	b := newBox(t)
	b.write(cronFile, `[{"id":"x","name":"mine","schedule":"0 1 * * *","command":"/bin/true","enabled":true}]`)
	ids := func() []string {
		var l []map[string]any
		j, err := os.ReadFile(cronFile)
		if err != nil || json.Unmarshal(j, &l) != nil {
			t.Fatal(err)
		}
		var r []string
		for _, e := range l {
			r = append(r, e["id"].(string))
		}
		return r
	}
	var out bytes.Buffer
	if err := schedule(&out); err != nil || !slices.Equal(ids(), []string{"x", jobID}) {
		t.Fatal(err, ids())
	}
	if err := writeCron(false, 10); err != nil || !slices.Equal(ids(), []string{"x"}) {
		t.Fatal(err, ids())
	}
	b.write(cronFile, `{broken`)
	if err := writeCron(true, 10); err == nil {
		t.Fatal("a damaged list was overwritten")
	}
	cronUpdate = "false"
	b.write(cronFile, `[]`)
	if err := writeCron(true, 10); err == nil {
		t.Fatal("a failed update was not said")
	}
}

func TestSettings(t *testing.T) {
	b := newBox(t)
	b.write(filepath.Join(pluginDir, "settings.json"), `{broken`)
	s, err := readSettings()
	if err == nil || !s.Disks || s.Interval != 10 {
		t.Fatal(s, err)
	}
	b.write(filepath.Join(pluginDir, "settings.json"), `{"enabled":true,"interval_minutes":7,"fill_percent":500,"ignore":null}`)
	s, err = readSettings()
	if err != nil || s.Interval != 10 || s.Fill != 90 || s.Ignore == nil || !s.Disks {
		t.Fatal(s, err)
	}
}

func TestMessageFits(t *testing.T) {
	long := strings.Repeat("ä", 2000)
	c := clip(long, limit)
	if len(c) > limit || !strings.HasSuffix(c, "ä...") {
		t.Fatal(len(c))
	}
}

func TestRefusalIsOnStderr(t *testing.T) {
	newBox(t)
	var out, errs bytes.Buffer
	if answer(context.Background(), &out, &errs, []string{"nonsense"}) != 1 || out.Len() != 0 || !strings.Contains(errs.String(), "usage") {
		t.Fatal(out.String(), errs.String())
	}
}

// The stick, the file systems in memory and memory, with a made-up statfs.
func TestSpace(t *testing.T) {
	b := newBox(t)
	b.only("space")
	free := map[string]uint64{bootDir: 20 * gib, "/": 2 * gib, "/tmp": 2 * gib}
	size := map[string]uint64{bootDir: 30 * gib, "/": 2 * gib, "/tmp": 2 * gib}
	device := map[string]uint64{bootDir: 1, "/": 2, "/tmp": 3}
	statfs = func(path string) (fsUse, error) { return fsUse{size[path], free[path], device[path]}, nil }
	b.expect(b.round()) // control
	b.write(filepath.Join(bootDir, "optional", "backups", "a"), strings.Repeat("x", 4000))
	b.write(filepath.Join(bootDir, "optional", "small", "b"), "x")
	b.write(filepath.Join(bootDir, "rootfs"), strings.Repeat("x", 1000))
	free[bootDir] = 500 * mib
	b.expect(b.round(), "warning|The boot stick is nearly full|500 MB of 30.0 GB is free on the boot stick. The most is in "+filepath.Join(bootDir, "optional", "backups"))
	b.expect(b.round())
	free[bootDir] = 1100 * mib // above the limit, not yet a fifth above
	b.expect(b.round())
	free[bootDir] = 2 * gib
	b.expect(b.round(), "Well again: The boot stick")
	free["/tmp"] = 100 * mib
	b.expect(b.round(), "/tmp is nearly full")
	free["/tmp"] = 2 * gib
	b.expect(b.round(), "Well again: /tmp")
}

// A large ZFS cache is not used-up memory: ZFS gives it back.
func TestMemoryCountsTheZFSCache(t *testing.T) {
	b := newBox(t)
	b.only("space")
	b.write(memInfo, "MemTotal:       32505856 kB\nMemAvailable:     409600 kB\n")
	b.write(arcStats, "13 1 0x01\nname type data\nsize 4 5690831667\nc_min 4 1073741824\n")
	for range 4 {
		b.expect(b.round())
	}
	b.write(arcStats, "size 4 1073741824\nc_min 4 1073741824\n") // control: nothing to give back
	b.expect(b.round())
	b.expect(b.round())
	b.expect(b.round(), "running out of memory|400 MB of 31.0 GB")
}

func TestUnreadableRecordIsNotWrittenOver(t *testing.T) {
	b := newBox(t)
	// A folder in the file's place: reading fails, and it is not damaged content.
	if err := os.MkdirAll(filepath.Join(pluginDir, "state.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.expect(b.round())
	if err := check(context.Background(), io.Discard, false); err == nil {
		t.Error("no error")
	}
	if _, err := os.Stat(filepath.Join(runDir, "state.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a new record was written: %v", err)
	}
}
