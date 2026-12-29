package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOnFailureContainer(t *testing.T) {
	b := containerBox(t)
	b.cmd["docker inspect"] = answerOf{out: strings.Replace(inspectOf("exited", "on-failure", ""), `"ExitCode":1`, `"ExitCode":0`, 1)}
	b.round()
	b.expect(b.round()) // it finished its work
	b.cmd["docker inspect"] = answerOf{out: inspectOf("exited", "on-failure", "")}
	b.round()
	b.expect(b.round(), "Container web is not running")
}

func TestJobEndedBySignal(t *testing.T) {
	for _, end := range []string{"9", "11, dumped core"} {
		b := newBox(t)
		b.only("jobs")
		b.cmd["crontab -l"] = answerOf{out: "0 3 * * * /bin/job\n"}
		b.round()
		b.log(cronLog("10", "/bin/job", false) +
			"2026-12-29T13:15:01.190887+00:00 nas CRON[9]: (CRON) error (grandchild #10 terminated by signal " + end + ")\n")
		b.expect(b.round(), `The job "job" was ended by signal `+strings.Split(end, ",")[0]+`.`)
		// a run that is ended again is no recovery
		b.log(cronLog("11", "/bin/job", false) +
			"2026-12-29T13:16:01.190887+00:00 nas CRON[9]: (CRON) error (grandchild #11 terminated by signal " + end + ")\n")
		b.expect(b.round())
		b.expect(b.round())
	}
}

// The logged forms are what cron 3.0pl1-197 wrote for these crontab lines (Debian trixie).
func TestAsLogged(t *testing.T) {
	for crontab, logged := range map[string]string{
		`: bs a\\b c\\\%d e\%f g\nh; exit 4`:    `: bs a\b c\%d e%f g\nh; exit 4`,
		": utf-ä€; exit 3":                      `: utf-\303\244\342\202\254; exit 3`,
		"printf 'tab\tend'; exit 5 %stdin text": "printf 'tab^Iend'; exit 5 ",
		`echo a\\%input`:                        `echo a\`,
	} {
		if got := asLogged(crontab); got != logged {
			t.Errorf("%q: %q, cron writes %q", crontab, got, logged)
		}
	}
}

func TestJobNameHidesAssignments(t *testing.T) {
	newBox(t)
	for _, c := range []string{"PASSWORD=hunter2 /bin/sync", `KEY="my hunter2" /bin/sync`, `"hunter2"`} {
		if got := jobName(c); got != "unnamed" {
			t.Errorf("%s: %s", c, got)
		}
	}
	if got := jobName("/usr/local/bin/sync.sh -p hunter2"); got != "sync.sh" {
		t.Error(got)
	}
}

// A job that lasts while many others start is still known when it fails.
func TestLongJobAmongMany(t *testing.T) {
	b := newBox(t)
	b.only("jobs")
	b.cmd["crontab -l"] = answerOf{out: "0 3 * * * /bin/long\n* * * * * /bin/short\n"}
	alive = func(pid int) bool { return pid == 100 }
	b.round()
	text := cronLog("100", "/bin/long", false)
	for i := range 600 {
		text += cronLog(strconv.Itoa(1000+i), "/bin/short", false)
	}
	b.log(text)
	b.round()
	b.round()
	s, _ := readState()
	if len(s.Jobs.Runs) != 1 {
		t.Errorf("%d runs kept, only the one that still runs is wanted", len(s.Jobs.Runs))
	}
	// it ends; cron writes the line only after the next reading
	alive = func(int) bool { return false }
	b.round()
	b.log("2026-12-29T13:20:01.190887+00:00 nas CRON[99]: (CRON) error (grandchild #100 failed with exit status 3)\n")
	b.expect(b.round(), "Cron job long failed")
}

func TestStateThatCannotBeDecodedIsDamaged(t *testing.T) {
	b := newBox(t)
	b.write(filepath.Join(runDir, "state.json"), `{"checked":"yesterday"}`)
	if _, err := readState(); err == nil || !damaged(err) {
		t.Errorf("not taken as damaged: %v", err)
	}
}

// Go leaves _test.go files out of the program: a rule in one is never looked at.
func TestNoRuleInATestFile(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "\nfunc init() {") {
			t.Errorf("%s has an init: it is not in the program", f)
		}
	}
}

// A program that the kill does not end, as one stuck in the kernel.
func TestProgramThatCannotBeEnded(t *testing.T) {
	dir, proc, limit, reap, oldKill, oldWait := runDir, procDir, runLimit, reapLimit, kill, wait
	release := make(chan struct{})
	var stuck *exec.Cmd
	t.Cleanup(func() {
		close(release)
		if stuck != nil {
			if err := stuck.Process.Kill(); err != nil {
				t.Log(err)
			}
		}
		runDir, procDir, runLimit, reapLimit, kill, wait = dir, proc, limit, reap, oldKill, oldWait
	})
	runDir, procDir = t.TempDir(), "/proc"
	runLimit, reapLimit = 100*time.Millisecond, 100*time.Millisecond
	kill = func(c *exec.Cmd) error { stuck = c; return nil }
	wait = func(*exec.Cmd) error { <-release; return nil }
	began := time.Now()
	if _, _, err := execRun(context.Background(), "sleep", "60"); err == nil || time.Since(began) > 10*time.Second {
		t.Fatal(err, time.Since(began))
	}
	if _, _, err := execRun(context.Background(), "sleep", "60"); err == nil || !strings.Contains(err.Error(), "still not ended") {
		t.Error("started again:", err)
	}
	// control: once it is gone, the same command runs
	notes, err := filepath.Glob(filepath.Join(runDir, "stuck-*"))
	if err != nil || len(notes) != 1 {
		t.Fatal(notes, err)
	}
	if err := os.WriteFile(notes[0], []byte("999999999"), 0o600); err != nil {
		t.Fatal(err)
	}
	wait, kill, runLimit, reapLimit = oldWait, oldKill, limit, reap
	if _, code, err := execRun(context.Background(), "sleep", "0"); err != nil || code != 0 {
		t.Error(code, err)
	}
}

// The rules in the source are the rules in the program. A file whose name ends in
// _test.go is left out of the build, while the tests still see what it registers.
func TestBuiltProgramHasEveryRule(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	found := regexp.MustCompile(`register\(Rule\{\s*ID:\s*"([a-z_]+)"`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range found.FindAllStringSubmatch(string(b), -1) {
			want = append(want, m[1])
		}
	}
	binary := filepath.Join(t.TempDir(), "built")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	out, err := exec.Command(binary, "rules").Output()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(got)
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("the program has %v, the source %v", got, want)
	}
}
