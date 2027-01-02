// Failed cron jobs, from the lines MOS's cron writes to its own log (MOS keeps
// cron out of the system log):
// "CRON[pid]: (root) CMD (command)" at the start of a run, and
// "(CRON) error (grandchild #pid failed with exit status N)" when it fails, or
// "... terminated by signal N)", with ", dumped core" after it, when it is ended.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Jobs is what is remembered between two readings of the log.
type Jobs struct {
	Started bool            `json:"started"`
	Inode   uint64          `json:"inode"`
	Offset  int64           `json:"offset"`
	Runs    []cronRun       `json:"runs"`
	Job     map[string]*job `json:"job"`
}

type cronRun struct {
	PID  int    `json:"pid"`
	Hash string `json:"hash"`
	Gone bool   `json:"gone"` // had ended at the last reading: the next one has its failure line, if any
}

type job struct {
	Command string `json:"command"`
	Status  int    `json:"status"`
	Signal  int    `json:"signal"`
	Failed  bool   `json:"failed"`
	Probe   int    `json:"probe"` // a run after the failure; if it ends without one, the job is well
}

var (
	plainProgram = regexp.MustCompile(`^[A-Za-z0-9_./+-]+$`)

	cmdLine  = regexp.MustCompile(`CRON\[(\d+)\]: \([^)]*\) CMD \((.*)\)$`)
	failLine = regexp.MustCompile(`CRON\[\d+\]: \(CRON\) error \(grandchild #(\d+) (?:failed with exit status (\d+)|terminated by signal (\d+)(?:, dumped core)?)\)$`)
)

// asLogged is a crontab command as cron writes it to its log (cron 3.0pl1-197,
// do_command.c and misc.c): it ends at the first bare %, the backslash is taken off
// \% and \\, and every byte that is not printable ASCII is written out, ex. a tab
// as ^I and the two bytes of "ä" as \303\244.
func asLogged(c string) string {
	var b strings.Builder
	put := func(ch byte) {
		switch {
		case ch < ' ':
			b.Write([]byte{'^', ch + '@'})
		case ch == 0x7f:
			b.WriteString("^?")
		case ch > 0x7f:
			fmt.Fprintf(&b, `\%03o`, ch)
		default:
			b.WriteByte(ch)
		}
	}
	for i := 0; i < len(c) && c[i] != '%'; i++ {
		if c[i] == '\\' && i+1 < len(c) {
			i++
			if c[i] != '%' && c[i] != '\\' {
				put('\\')
			}
		}
		put(c[i])
	}
	return b.String()
}

func hash(c string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(c))))[:12]
}

// jobName is the name on MOS's cron page, else the program: a command can hold a password.
func jobName(command string) string {
	var list []struct{ Name, Command string }
	if b, err := os.ReadFile(cronFile); err == nil && json.Unmarshal(b, &list) == nil {
		for _, e := range list {
			if hash(asLogged(e.Command)) == hash(command) && e.Name != "" {
				return e.Name
			}
		}
	}
	// Only a plain program name or path: the first word can be PASSWORD=... as well.
	if f := strings.Fields(command); len(f) > 0 && plainProgram.MatchString(f[0]) {
		return filepath.Base(f[0])
	}
	return "unnamed"
}

func inode(st os.FileInfo) uint64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return s.Ino
	}
	return 0
}

// readFrom returns the complete lines of path from offset, at most 4 MiB, and where they end.
func readFrom(path string, offset int64) ([]string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, offset, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, offset, err
	}
	if st.Size() < offset {
		offset = 0
	}
	const most = 4 << 20
	if st.Size()-offset > most {
		offset = st.Size() - most
	}
	b, err := io.ReadAll(io.NewSectionReader(f, offset, most))
	if err != nil {
		return nil, offset, err
	}
	end := strings.LastIndexByte(string(b), '\n')
	if end < 0 {
		return nil, offset, nil
	}
	return strings.Split(string(b[:end]), "\n"), offset + int64(end) + 1, nil
}

// readLog returns the lines not read before, also across one rotation.
func (j *Jobs) readLog() ([]string, error) {
	st, err := os.Stat(cronLogFile)
	if err != nil {
		return nil, fmt.Errorf("the cron log %s cannot be read: %w", cronLogFile, err)
	}
	if !j.Started {
		j.Started, j.Inode = true, inode(st)
		if uptime().Hours() >= 1 {
			j.Offset = st.Size() // failures from before the plugin was there are not news
		}
	}
	var lines []string
	if inode(st) != j.Inode {
		if old, err := os.Stat(cronLogFile + ".1"); err == nil && inode(old) == j.Inode {
			if lines, _, err = readFrom(cronLogFile+".1", j.Offset); err != nil {
				return nil, err
			}
		}
		j.Inode, j.Offset = inode(st), 0
	}
	more, end, err := readFrom(cronLogFile, j.Offset)
	if err != nil {
		return nil, err
	}
	j.Offset = end
	return append(lines, more...), nil
}

var alive = func(pid int) bool {
	_, err := os.Stat(filepath.Join(procDir, strconv.Itoa(pid)))
	return err == nil
}

// addListed notes the commands of a crontab. users is 1 where a line names the
// user before the command.
func addListed(listed map[string]bool, tab string, users int) {
	for _, line := range strings.Split(tab, "\n") {
		f := strings.Fields(line)
		skip := 5
		if len(f) > 0 && strings.HasPrefix(f[0], "@") {
			skip = 1
		}
		skip += users
		if len(f) <= skip || strings.HasPrefix(f[0], "#") {
			continue
		}
		rest := line
		for _, w := range f[:skip] {
			rest = strings.TrimPrefix(strings.TrimLeft(rest, " \t"), w)
		}
		listed[hash(asLogged(strings.TrimLeft(rest, " \t")))] = true
	}
}

// addSystemJobs is false when a file is there and cannot be read: then no job can
// be said to be gone.
func addSystemJobs(listed map[string]bool) bool {
	files := []string{"/etc/crontab"}
	dir, err := os.ReadDir(onServer("/etc/cron.d"))
	all := err == nil || errors.Is(err, fs.ErrNotExist)
	for _, e := range dir {
		files = append(files, "/etc/cron.d/"+e.Name())
	}
	for _, f := range files {
		b, err := read(f)
		if err != nil {
			all = all && errors.Is(err, fs.ErrNotExist)
			continue
		}
		addListed(listed, string(b), 1)
	}
	return all
}

func jobs(ctx context.Context, s *State) (Result, error) {
	j := &s.Jobs
	lines, err := j.readLog()
	if err != nil {
		return Result{}, err
	}
	if j.Job == nil {
		j.Job = map[string]*job{}
	}
	// A run noted before this reading and ended without a failure line: well.
	for _, x := range j.Job {
		if x.Failed && x.Probe != 0 && !alive(x.Probe) && !slices.ContainsFunc(lines, func(l string) bool {
			m := failLine.FindStringSubmatch(l)
			return m != nil && m[1] == strconv.Itoa(x.Probe)
		}) {
			x.Failed, x.Probe = false, 0
		}
	}
	for _, line := range lines {
		if m := cmdLine.FindStringSubmatch(line); m != nil {
			pid, _ := strconv.Atoi(m[1])
			h := hash(m[2])
			x := j.Job[h]
			if x == nil {
				x = &job{Command: m[2], Failed: s.Items["job:"+h] != nil} // told before a restart
				j.Job[h] = x
			}
			if x.Failed && x.Probe == 0 {
				x.Probe = pid
			}
			j.Runs = append(j.Runs, cronRun{PID: pid, Hash: h})
		} else if m := failLine.FindStringSubmatch(line); m != nil {
			pid, _ := strconv.Atoi(m[1])
			for i := len(j.Runs) - 1; i >= 0; i-- {
				if j.Runs[i].PID == pid {
					if x := j.Job[j.Runs[i].Hash]; x != nil {
						x.Status, _ = strconv.Atoi(m[2])
						x.Signal, _ = strconv.Atoi(m[3])
						x.Failed, x.Probe = true, 0
					}
					break
				}
			}
		}
	}
	// A run is kept for as long as it lasts, however many start after it, and for one
	// reading more: cron writes the failure line after the run has ended.
	var open []cronRun
	for _, r := range j.Runs {
		if !r.Gone {
			r.Gone = !alive(r.PID)
			open = append(open, r)
		}
	}
	j.Runs = open
	// A job taken out of the crontab is forgotten.
	tab, code, err := run(ctx, "crontab", "-l")
	listed := map[string]bool{}
	known := false
	if err == nil && code == 0 {
		addListed(listed, string(tab), 0)
		// /etc/crontab and /etc/cron.d, where plugins keep theirs, are not in crontab -l.
		known = addSystemJobs(listed) && len(listed) > 0
	}
	for h := range j.Job {
		if known && !listed[h] {
			delete(j.Job, h)
		}
	}
	var r Result
	keys := make([]string, 0, len(j.Job))
	for h := range j.Job {
		keys = append(keys, h)
	}
	slices.Sort(keys)
	for _, h := range keys {
		x := j.Job[h]
		if !x.Failed || x.Status == 0 && x.Signal == 0 && s.Items["job:"+h] != nil {
			continue
		}
		name := jobName(x.Command)
		ended := fmt.Sprintf("ended with exit status %d", x.Status)
		if x.Signal != 0 {
			ended = fmt.Sprintf("was ended by signal %d", x.Signal)
		}
		r.Items = append(r.Items, Item{Key: "job:" + h, Title: "Cron job " + name + " failed", Level: levelWarning, Rank: 1,
			Happened: fmt.Sprintf("The job %q %s.", name, ended),
			Why:      "What it should have done may not be done.",
			Do:       "Run its command by hand in a terminal to see the message (Settings, Cron shows the command)."})
	}
	r.Absent = func(key string) Outcome {
		h := strings.TrimPrefix(key, "job:")
		if x := j.Job[h]; x != nil {
			if x.Failed {
				return Unknown
			}
			return Well
		}
		if known && !listed[h] {
			return Gone
		}
		return Unknown
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return r, err
	}
	return r, nil
}
