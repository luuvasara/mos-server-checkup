// mos-server-checkup looks at disks, pools, containers, cron jobs and UPS
// monitoring, and sends a MOS notification for what is wrong and when it is
// well again.
// usage: mos-server-checkup check [--report] | status | test | schedule | guard | stop-guard | remove
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The places the program uses; tests point them elsewhere.
var (
	pluginDir   = "/boot/optional/plugins/server-checkup" // settings and what was told: kept over a restart
	runDir      = "/var/lib/mos-server-checkup"           // in memory
	ownLog      = "/var/log/mos-server-checkup.log"
	cronLogFile = "/var/log/cron"
	cronFile    = "/boot/config/system/cron.json"
	cronUpdate  = "/usr/local/bin/mos-cron_update"
	socket      = "/var/run/mos-notify.sock"
	poolsFile   = "/boot/config/pools.json"
	dockerConf  = "/boot/config/docker.json"
	autostarts  = "/var/lib/docker/mos/containers"
	nutConf     = "/boot/config/system/nut.json"
	mountsFile  = "/proc/self/mounts"
	procDir     = "/proc"
)

const self = "/usr/bin/plugins/mos-server-checkup"

// Settings is the file the page saves.
type Settings struct {
	Enabled    bool `json:"enabled"`
	Interval   int  `json:"interval_minutes"`
	Disks      bool `json:"disks"`
	Pools      bool `json:"pools"`
	Fill       int  `json:"fill_percent"` // 0: no fill warning
	Containers bool `json:"containers"`
	Jobs       bool `json:"jobs"`
	UPS        bool `json:"ups"`
	Space      bool `json:"space"`
	// Configuration are the rules: settings that will cause trouble later.
	Configuration bool     `json:"configuration"`
	Ignore        []string `json:"ignore"`
	NoticesMOS    bool     `json:"notices_mos"`       // check plugins against the MOS Hub's list
	NoticesOwn    bool     `json:"notices_luuvasara"` // and against ours
}

// DefaultSettings check everything.
func DefaultSettings() Settings {
	return Settings{Enabled: true, Interval: 10, Disks: true, Pools: true, Fill: 90, Containers: true, Jobs: true, UPS: true, Space: true, Configuration: true, NoticesMOS: true, NoticesOwn: true, Ignore: []string{}}
}

var intervals = map[int]string{5: "*/5 * * * *", 10: "*/10 * * * *", 15: "*/15 * * * *", 30: "*/30 * * * *", 60: "7 * * * *"}

// readSettings returns usable settings even with an error: a missing file is the
// defaults, a damaged one is the defaults and the error.
func readSettings() (Settings, error) {
	s := DefaultSettings()
	b, err := os.ReadFile(filepath.Join(pluginDir, "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		return DefaultSettings(), fmt.Errorf("the settings cannot be read, so the defaults apply (everything is checked): %w. Save them again on the page", err)
	}
	if intervals[s.Interval] == "" {
		s.Interval = 10
	}
	if s.Fill < 0 || s.Fill > 99 {
		s.Fill = 90
	}
	if s.Ignore == nil {
		s.Ignore = []string{}
	}
	return s, nil
}

// limit is the longest message: MOS's notification service reads 1024 bytes of JSON.
const limit = 600

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n-3], "") + "..."
}

// plain keeps a name from a drive or a program from being more than text where
// the message ends up: no control characters and no angle brackets.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '<' || r == '>' {
			return ' '
		}
		return r
	}, s)
}

// seen ends every message: MOS's own list does not say how a problem stands.
const seen = " State: Server Checkup page."

// encode makes the message as JSON of at most 1024 bytes: what MOS reads. Quotes
// and backslashes grow in it, so the text gives way until it fits.
func encode(title, message, priority string) ([]byte, error) {
	for most := limit; ; most -= 50 {
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		err := e.Encode(map[string]string{"title": clip(plain(title), 120), "message": clip(plain(message), most-len(seen)) + seen, "priority": priority})
		if err != nil || b.Len() <= 1024 || most <= 100 {
			return b.Bytes(), err
		}
	}
}

// notify hands MOS's notification service one message, as JSON made here.
var notify = func(title, message, priority string) error {
	c, err := net.DialTimeout("unix", socket, 3*time.Second)
	if err != nil {
		return fmt.Errorf("notification not sent: %w", err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	b, err := encode(title, message, priority)
	if err != nil {
		return err
	}
	_, err = c.Write(b)
	return err
}

// What one program gets: its time, and a little more for it to be gone after the kill.
var (
	runLimit  = 30 * time.Second
	reapLimit = 5 * time.Second
	kill      = func(c *exec.Cmd) error { return c.Process.Kill() }
	wait      = (*exec.Cmd).Wait
)

// run starts a program and returns its standard output and exit status; err is
// set only when it could not run or did not end in time. No shell is involved.
var run = execRun

// execRun does not wait for a program that the kill does not end, ex. one stuck
// in the kernel on a dead disk. It is noted, and not started again while it lives.
func execRun(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	line := strings.Join(append([]string{name}, args...), "\x00") + "\x00"
	note := filepath.Join(runDir, fmt.Sprintf("stuck-%x", sha256.Sum256([]byte(line))))
	if pid, err := os.ReadFile(note); err == nil {
		if now, err := os.ReadFile(filepath.Join(procDir, string(pid), "cmdline")); err == nil && string(now) == line {
			return nil, -1, fmt.Errorf("an earlier %s has still not ended (process %s), so it is not started again", name, pid)
		}
		if err := os.Remove(note); err != nil {
			return nil, -1, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, runLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Cancel = func() error { return kill(cmd) }
	cmd.WaitDelay = 2 * time.Second // nor for a child of it that keeps the output open
	if err := cmd.Start(); err != nil {
		return nil, -1, err
	}
	pid, waited, done := cmd.Process.Pid, wait, make(chan error, 1)
	go func() { done <- waited(cmd) }()
	var err error
	select {
	case err = <-done:
	case <-time.After(runLimit + reapLimit):
		late := fmt.Errorf("%s gave no answer within %v and could not be ended", name, runLimit)
		if err := os.MkdirAll(runDir, 0o700); err != nil {
			return nil, -1, errors.Join(late, err)
		}
		return nil, -1, errors.Join(late, os.WriteFile(note, []byte(strconv.Itoa(pid)), 0o600))
	}
	out := stdout.Bytes()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return out, -1, fmt.Errorf("%s gave no answer within %v", name, runLimit)
	case errors.As(err, &exit):
		return out, exit.ExitCode(), nil
	case err != nil:
		return out, -1, err
	}
	return out, 0, nil
}

var uptime = func() time.Duration {
	b, err := os.ReadFile(filepath.Join(procDir, "uptime"))
	var s float64
	if err == nil {
		_, err = fmt.Sscan(string(b), &s)
	}
	if err != nil {
		return 24 * time.Hour
	}
	return time.Duration(s * float64(time.Second))
}

// lock takes an exclusive lock on a file in runDir; ok is false if another holds it.
func lock(name string, wait bool) (release func(), ok bool, err error) {
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(filepath.Join(runDir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() { f.Close() }, true, nil
}

func replaceFile(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "new-*.mos-server-checkup")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}

func show(out io.Writer, v any) error { return json.NewEncoder(out).Encode(v) }

const usage = "usage: mos-server-checkup check [--report] | status | test | schedule | guard | stop-guard | remove | rules"

func command(ctx context.Context, out io.Writer, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch {
	case args[0] == "check" && (len(args) == 1 || len(args) == 2 && args[1] == "--report"):
		return check(ctx, out, len(args) == 2)
	case len(args) != 1:
	case args[0] == "status":
		return status(out)
	case args[0] == "rules": // which rules this program was built with
		ids := []string{}
		for _, r := range rules {
			ids = append(ids, r.ID)
		}
		return show(out, ids)
	case args[0] == "test":
		if err := notify("Server Checkup: test", "This is a test from the Server Checkup page. Alerts and \"well again\" messages arrive this way.", "warning"); err != nil {
			return err
		}
		return show(out, map[string]bool{"sent": true})
	case args[0] == "schedule": // after the settings were saved
		set, _ := readSettings()
		return errors.Join(pruneLists(set), schedule(out))
	case args[0] == "guard":
		return guard(ctx)
	case args[0] == "stop-guard":
		return stopGuard()
	case args[0] == "remove": // at uninstall
		if err := errors.Join(stopGuard(), writeCron(false, DefaultSettings().Interval)); err != nil {
			return err
		}
		if err := os.Remove(ownLog); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return os.RemoveAll(runDir)
	}
	return errors.New(usage)
}

// answer runs one command and returns its exit status. A refusal is JSON on
// stderr: of a command that fails, MOS hands the page stderr and drops stdout.
func answer(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	err := command(ctx, stdout, args)
	if err == nil {
		return 0
	}
	if show(stderr, map[string]string{"error": err.Error()}) != nil {
		fmt.Fprintln(stderr, err)
	}
	return 1
}

func main() {
	// MOS starts plugins and cron jobs with a short PATH.
	if err := os.Setenv("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Setenv("LC_ALL", "C")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := answer(ctx, os.Stdout, os.Stderr, os.Args[1:])
	stop()
	os.Exit(code)
}
