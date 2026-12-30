// The schedule, and the small program that says when the checks stop.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const jobID = "mos-server-checkup"

// writeCron puts the plugin's own entry into MOS's cron list, or removes it.
// Other entries are kept. The list is on the flash drive: written only on change.
func writeCron(on bool, interval int) error {
	if err := os.MkdirAll(filepath.Dir(cronFile), 0o755); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(cronFile))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	list := []map[string]any{}
	b, err := os.ReadFile(cronFile)
	if err == nil && len(strings.TrimSpace(string(b))) > 0 {
		err = json.Unmarshal(b, &list)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the schedule was not changed, as MOS's cron list %s cannot be read: %w. Repair that file, then save again", cronFile, err)
	}
	entry := map[string]any{"id": jobID, "name": "Server Checkup", "schedule": intervals[interval], "enabled": true, "scriptPath": nil,
		"command": self + " check >> " + ownLog + " 2>&1"}
	i := slices.IndexFunc(list, func(e map[string]any) bool { return e["id"] == jobID })
	same := on && i >= 0 && list[i]["command"] == entry["command"] && list[i]["schedule"] == entry["schedule"] && list[i]["enabled"] == true
	if !same && (on || i >= 0) {
		list = slices.DeleteFunc(list, func(e map[string]any) bool { return e["id"] == jobID })
		if on {
			list = append(list, entry)
		}
		if list == nil {
			list = []map[string]any{}
		}
		b, err := json.MarshalIndent(list, "", "  ")
		if err != nil {
			return err
		}
		if err := replaceFile(cronFile, append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	// MOS builds the crontab from the list; after a restart it has to be told again.
	if out, err := exec.Command(cronUpdate).CombinedOutput(); err != nil {
		return fmt.Errorf("%s failed, so the schedule may not be active: %w %s", cronUpdate, err, out)
	}
	return nil
}

func schedule(out io.Writer) error {
	set, settingsErr := readSettings()
	err := writeCron(set.Enabled, set.Interval)
	if set.Enabled {
		err = errors.Join(err, startGuard())
	} else {
		err = errors.Join(err, stopGuard())
	}
	if err := errors.Join(err, settingsErr); err != nil {
		return err
	}
	return show(out, map[string]bool{"scheduled": set.Enabled})
}

var startGuard = func() error {
	release, free, err := lock("guard.lock", false)
	if err != nil || !free {
		return err // running already
	}
	release()
	cmd := exec.Command(self, "guard")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // it outlives the call that started it
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("the guard did not start: %w", err)
	}
	return cmd.Process.Release()
}

// stopGuard ends the guard, if the process named in its file is the guard.
func stopGuard() error {
	b, err := os.ReadFile(filepath.Join(runDir, "guard.pid"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return nil
	}
	cmdline, err := os.ReadFile(filepath.Join(procDir, strconv.Itoa(pid), "cmdline"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.HasSuffix(string(cmdline), "mos-server-checkup\x00guard\x00") {
		return nil
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}

// watch is one look of the guard: tell once when no check has come for too long.
func watch(started, now time.Time) error {
	set, err := readSettings()
	if err != nil || !set.Enabled {
		return err
	}
	last := started
	if st, err := os.Stat(filepath.Join(runDir, "state.json")); err == nil && st.ModTime().After(last) {
		last = st.ModTime()
	}
	stalled := filepath.Join(runDir, "stalled")
	if now.Sub(last) <= time.Duration(2*set.Interval+3)*time.Minute {
		return nil
	}
	// listed puts the sent message on the list, unless this stall is on it already.
	listed := func(at time.Time) error {
		return updateHistory(now, func(h *history) {
			if !slices.ContainsFunc(h.Messages, func(m Message) bool { return m.Key == stalledKey && !m.At.Before(last) }) {
				h.add(Message{Key: stalledKey, Title: "Server Checkup stopped checking", Text: "No check has run since " + last.Format("2 Jan 15:04") + ".", Level: levelError, At: at})
			}
		})
	}
	// Told already: a list that could not be written then is tried again.
	if st, err := os.Stat(stalled); err == nil {
		return listed(st.ModTime())
	}
	if err := notify("Server Checkup stopped checking", fmt.Sprintf("No check has run since %s, though one is due every %d minutes. "+
		"Disks, pools, containers and jobs are not watched now. See that the cron service runs (Settings, Cron) and look at %s.",
		last.Format("2 Jan 15:04"), set.Interval, ownLog), "alert"); err != nil {
		return err
	}
	marked := os.WriteFile(stalled, nil, 0o600)
	return errors.Join(marked, listed(now))
}

func guard(ctx context.Context) error {
	release, free, err := lock("guard.lock", false)
	if err != nil || !free {
		return err
	}
	defer release()
	if err := os.WriteFile(filepath.Join(runDir, "guard.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	started := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Minute):
		}
		if err := watch(started, time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}
