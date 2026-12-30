// The boot stick, the file systems that live in memory, and memory itself.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

var (
	bootDir  = "/boot"
	rootDir  = "/"
	tmpDir   = "/tmp"
	memInfo  = "/proc/meminfo"
	arcStats = "/proc/spl/kstat/zfs/arcstats"
)

const (
	mib = 1 << 20
	gib = 1 << 30
)

type fsUse struct{ size, free, device uint64 }

var statfs = func(path string) (fsUse, error) {
	var s syscall.Statfs_t
	var st syscall.Stat_t
	if err := syscall.Statfs(path, &s); err != nil {
		return fsUse{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := syscall.Stat(path, &st); err != nil {
		return fsUse{}, fmt.Errorf("%s: %w", path, err)
	}
	return fsUse{s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), uint64(st.Dev)}, nil
}

func amount(n uint64) string {
	if n >= gib {
		return fmt.Sprintf("%.1f GB", float64(n)/gib)
	}
	return fmt.Sprintf("%d MB", n/mib)
}

// space warns before the stick or the memory is full. Under the limit it is told;
// it is well again a fifth above it, so a value at the edge does not flap.
func space(context.Context) (Result, error) {
	var r Result
	well := map[string]bool{}
	var trouble []error
	look := func(key string, free, limit uint64, item func() Item) {
		switch {
		case free < limit:
			i := item()
			i.Key = key
			r.Items = append(r.Items, i)
		case free >= limit+limit/5:
			well[key] = true
		}
	}
	gone := map[string]bool{}
	r.Absent = func(key string) Outcome {
		if gone[key] {
			return Gone // no folder of its own any more, nothing to say
		}
		if well[key] {
			return Well
		}
		return Unknown
	}

	boot, err := statfs(bootDir)
	if err != nil {
		trouble = append(trouble, err)
	} else if boot.size > 0 {
		look("space:boot", boot.free, min(boot.size/10, gib), func() Item {
			happened := fmt.Sprintf("%s of %s is free on the boot stick.", amount(boot.free), amount(boot.size))
			if name, n := biggest(bootDir); name != "" {
				happened += fmt.Sprintf(" The most is in %s (%s).", name, amount(n))
			}
			i := Item{Title: "The boot stick is nearly full", Level: levelWarning, Rank: 1, Happened: happened,
				Why: "When it is full, saving a setting fails and can leave the file cut short, so a pool or share is gone at the next start.",
				Do:  "Remove what is not needed there, ex. old backups or downloads."}
			if boot.free < 100*mib {
				i.Level, i.Rank = levelError, 2
			}
			return i
		})
	}

	root, err := statfs(rootDir)
	if err != nil {
		trouble = append(trouble, err)
	}
	inMemory := func(key, path string, u fsUse) {
		look(key, u.free, u.size/10, func() Item {
			return Item{Title: path + " is nearly full (it is in memory)", Level: levelError, Rank: 1,
				Happened: fmt.Sprintf("%s of %s is free on %s.", amount(u.free), amount(u.size), path),
				Why:      "When it is full, programs and the web pages stop working.",
				Do:       "Look for large files with du -xh " + path + " in a terminal, ex. a download or a log, and move them to a pool."}
		})
	}
	if root.size > 0 {
		inMemory("space:root", rootDir, root)
	}
	if tmp, err := statfs(tmpDir); err != nil {
		trouble = append(trouble, err)
	} else if tmp.size > 0 && tmp.device != root.device {
		inMemory("space:tmp", tmpDir, tmp)
	} else if tmp.size > 0 && root.size > 0 {
		gone["space:tmp"] = true
	}

	total, available, err := memory()
	if err != nil {
		trouble = append(trouble, err)
	} else {
		look("space:memory", available, min(total/20, gib), func() Item {
			return Item{Title: "The server is running out of memory", Level: levelWarning, Rank: 1, Confirm: 3,
				Happened: fmt.Sprintf("%s of %s memory can still be used.", amount(available), amount(total)),
				Why:      "When none is left, the system ends programs to free some.",
				Do:       "See on the dashboard what uses it; stop or limit a container or virtual machine."}
		})
	}
	return r, errors.Join(trouble...)
}

// memory gives the total and what programs can still get: what the kernel calls
// available, plus the part of the ZFS cache that ZFS gives back when asked. The
// kernel counts that cache as used.
func memory() (total, available uint64, err error) {
	values, err := numbers(memInfo)
	if err != nil {
		return 0, 0, err
	}
	total, available = values["MemTotal:"]*1024, values["MemAvailable:"]*1024
	if total == 0 {
		return 0, 0, fmt.Errorf("%s does not say how much memory there is", memInfo)
	}
	arc, err := numbers(arcStats)
	if errors.Is(err, fs.ErrNotExist) {
		return total, available, nil // no ZFS here
	}
	if err != nil {
		return 0, 0, err
	}
	if arc["size"] > arc["c_min"] {
		available += arc["size"] - arc["c_min"]
	}
	return total, available, nil
}

// numbers reads lines of "name ... number" (meminfo, arcstats).
func numbers(path string) (map[string]uint64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]uint64{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		w := strings.Fields(s.Text())
		if len(w) < 2 {
			continue
		}
		i := len(w) - 1
		if w[i] == "kB" {
			i--
		}
		if n, err := strconv.ParseUint(w[i], 10, 64); err == nil {
			out[w[0]] = n
		}
	}
	return out, s.Err()
}

// biggest names the file or folder, at most two levels down, that holds the most.
// What cannot be read is left out: the answer is a hint.
func biggest(dir string) (string, uint64) {
	sizes := map[string]uint64{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil
		}
		parts := strings.SplitN(rel, string(filepath.Separator), 3)
		sizes[filepath.Join(dir, parts[0], strings.Join(parts[1:min(len(parts), 2)], ""))] += uint64(st.Size())
		return nil
	})
	if err != nil {
		return "", 0
	}
	name, most := "", uint64(0)
	for k, n := range sizes {
		if n > most || n == most && k < name {
			name, most = k, n
		}
	}
	return name, most
}
