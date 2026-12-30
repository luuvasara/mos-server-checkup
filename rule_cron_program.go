// A cron job that names a program which is not there.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// deviceOf says which file system a path is on.
var deviceOf = func(path string) (uint64, error) {
	var st syscall.Stat_t
	err := syscall.Stat(path, &st)
	return uint64(st.Dev), err
}

// notThere says that a program is missing, as far as can be seen without reading
// a mounted pool or disk: looking there could wake a sleeping drive. A pool that
// is not mounted is just a missing folder, so that is still seen.
func notThere(path string) bool {
	system, err := deviceOf(onServer("/"))
	if err != nil {
		return false
	}
	stick, stickErr := deviceOf(onServer("/boot"))
	at := "/"
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for links := 0; len(parts) > 0; {
		next := filepath.Join(at, parts[0])
		parts = parts[1:]
		// A link is read and followed by its text: asking about what it points at
		// could look into a pool.
		if to, err := os.Readlink(onServer(next)); err == nil {
			if links++; links > 10 {
				return false
			}
			if strings.HasPrefix(to, "/") {
				at = "/"
			}
			parts = append(strings.Split(strings.Trim(to, "/"), "/"), parts...)
			continue
		}
		at = next
		device, err := deviceOf(onServer(at))
		if err != nil {
			return errors.Is(err, fs.ErrNotExist)
		}
		if device != system && (stickErr != nil || device != stick) {
			return false
		}
	}
	return false
}

func init() {
	register(Rule{
		ID: "cron_program", Level: levelWarning,
		Title: "A cron job's program is not there",
		Why:   "The job fails every time it is due, and whatever it was to do is not done.",
		Fix:   "Correct the path or remove the job. A program on a pool is missing when the pool is not mounted.",
		Link:  "/mosSettings/cron",
		Find: func(_ context.Context) ([]Found, error) {
			b, err := read(cronFile)
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			var jobs []struct {
				ID, Name, Command string
				Enabled           bool
			}
			if err == nil {
				err = json.Unmarshal(b, &jobs)
			}
			if err != nil {
				return nil, errors.New("MOS's list of cron jobs cannot be read")
			}
			var found []Found
			for _, j := range jobs {
				word := strings.Fields(j.Command)
				// only a plain path: anything the shell would rewrite is left alone
				if !j.Enabled || len(word) == 0 || !strings.HasPrefix(word[0], "/") || strings.ContainsAny(word[0], "\"'$*?\\;&|<>(){}[]`") {
					continue
				}
				if notThere(word[0]) {
					found = append(found, Found{ID: cmp.Or(j.ID, j.Name), What: "Job " + j.Name + " runs " + word[0] + ", which does not exist."})
				}
			}
			return found, nil
		},
		Tests: []Case{
			{Name: "gone", Files: map[string]string{"boot/config/system/cron.json": `[{"id":"a","name":"copy","command":"/mnt/x/copy.sh","enabled":true}]`}, Want: "which does not exist"},
			{Name: "there", Files: map[string]string{"mnt/x/copy.sh": "", "boot/config/system/cron.json": `[{"id":"a","name":"copy","command":"/mnt/x/copy.sh -a","enabled":true}]`}},
			{Name: "a pattern", Files: map[string]string{"boot/config/system/cron.json": `[{"id":"a","name":"copy","command":"/mnt/x/job[1]","enabled":true}]`}},
			{Name: "switched off", Files: map[string]string{"boot/config/system/cron.json": `[{"id":"a","name":"copy","command":"/mnt/x/copy.sh","enabled":false}]`}},
		},
	})
}
