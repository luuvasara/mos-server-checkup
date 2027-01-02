// The checks. None wakes a sleeping disk, and none changes anything.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type aCheck struct {
	name, title string
	on          bool
	run         func(context.Context) (Result, error)
}

func checks(set Settings, s *State) []aCheck {
	list := []aCheck{
		{"disk", "Disk health", set.Disks, disks},
		{"zfs", "ZFS pools", set.Pools, func(ctx context.Context) (Result, error) { return zfs(ctx, s) }},
		{"fill", "Pool fill level", set.Pools && set.Fill > 0, func(ctx context.Context) (Result, error) { return fill(ctx, set.Fill) }},
		{"btrfs", "Btrfs pools", set.Pools, btrfs},
		{"mount", "Mounted pools", set.Pools, mounted},
		{"container", "Containers", set.Containers, containers},
		{"job", "Cron jobs", set.Jobs, func(ctx context.Context) (Result, error) { return jobs(ctx, s) }},
		{"ups", "UPS monitoring", set.UPS, ups},
		{"space", "Boot stick and memory", set.Space, space},
	}
	for _, r := range ruleChecks() {
		r.on = set.Configuration
		if r.name == pluginRule {
			r.on = set.anyNotices() // switches of its own
		}
		list = append(list, r)
	}
	return list
}

var keyChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func clean(s string) string { return strings.Trim(keyChars.ReplaceAllString(s, "-"), "-") }

// missing says that a program is not installed.
func missing(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist)
}

// ---- disks

var notDisks = regexp.MustCompile(`^(zram|zd|loop|ram|md|nmd|nbd|sr|fd|dm-)`)

type smart struct {
	Smartctl struct {
		Messages []struct {
			String string `json:"string"`
		} `json:"messages"`
	} `json:"smartctl"`
	Status *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	NVMe *struct {
		Critical int   `json:"critical_warning"`
		Media    int64 `json:"media_errors"`
	} `json:"nvme_smart_health_information_log"`
	Support *struct {
		Available bool `json:"available"`
	} `json:"smart_support"`
}

// The NVMe warning bits, without temperature (2): MOS reports temperatures itself.
var nvmeBits = []struct {
	bit  int
	text string
}{{1, "spare space is low"}, {4, "the drive reports lost reliability"}, {8, "the drive is read-only"}, {16, "its power-loss memory backup failed"}, {32, "its persistent memory area is read-only or unreliable"}}

func noSMART(a smart) bool {
	return slices.ContainsFunc(a.Smartctl.Messages, func(m struct {
		String string `json:"string"`
	}) bool {
		return strings.Contains(m.String, "Unable to detect device type") || strings.Contains(m.String, "Unknown USB bridge")
	})
}

// hasSMART says that the disk is one that should answer about its health. USB
// sticks and virtual disks often cannot, and are not judged.
func hasSMART(a smart, transport string) bool {
	if a.Support != nil && !a.Support.Available {
		return false
	}
	return transport == "sata" || transport == "sas" || transport == "nvme"
}

// openFailed says that smartctl could not open the disk. It ends with the same
// status as for a sleeping one. An empty card reader has no medium to open.
func openFailed(a smart) bool {
	return slices.ContainsFunc(a.Smartctl.Messages, func(m struct {
		String string `json:"string"`
	}) bool {
		return strings.Contains(m.String, "open device") && strings.Contains(m.String, "failed") && !strings.Contains(m.String, "No medium")
	})
}

func disks(ctx context.Context) (Result, error) {
	out, code, err := run(ctx, "lsblk", "-J", "-d", "-o", "NAME,TYPE,SERIAL,MODEL,TRAN")
	var list struct {
		Devices []struct{ Name, Type, Serial, Model, Tran string } `json:"blockdevices"`
	}
	if err == nil && code != 0 {
		err = fmt.Errorf("lsblk failed with status %d", code)
	}
	if err == nil {
		err = json.Unmarshal(out, &list)
	}
	if err != nil {
		return Result{}, err
	}
	var r Result
	listed, examined := map[string]bool{}, map[string]bool{}
	var trouble error
	for _, d := range list.Devices {
		if d.Type != "disk" || notDisks.MatchString(d.Name) {
			continue
		}
		id := clean(d.Serial)
		if id == "" || listed["disk:"+id] {
			id = d.Name
		}
		key := "disk:" + id
		listed[key] = true
		out, code, err := run(ctx, "smartctl", "-n", "standby", "-j", "-H", "-A", "/dev/"+d.Name)
		if err == nil && code&1 != 0 {
			// A virtual disk or a USB stick smartctl has no way to ask: nothing to know, no fault.
			var a smart
			if json.Unmarshal(out, &a) == nil && noSMART(a) {
				continue
			}
			err = fmt.Errorf("smartctl failed with status %d", code)
		}
		if err != nil {
			trouble = fmt.Errorf("%s: %w", d.Name, err)
			continue
		}
		var a smart
		if err := json.Unmarshal(out, &a); err != nil {
			trouble = fmt.Errorf("%s: smartctl's answer cannot be read: %w", d.Name, err)
			continue
		}
		// Asleep or no SMART at all: nothing is known.
		if a.Status == nil && a.NVMe == nil {
			if code&2 != 0 && openFailed(a) {
				trouble = fmt.Errorf("%s: smartctl cannot open it", d.Name)
			} else if code&4 != 0 && hasSMART(a, d.Tran) {
				trouble = fmt.Errorf("%s: the drive did not answer smartctl's question about its health; see that the backup is current and run smartctl -a /dev/%s in a terminal", d.Name, d.Name)
			}
			continue
		}
		examined[key] = true
		var what []string
		rank := 0
		// For NVMe "not passed" is any warning bit, temperature too: the bits say which.
		if a.NVMe == nil && a.Status != nil && !a.Status.Passed {
			what, rank = append(what, "the drive's own health test says it is failing"), 1000
		}
		if a.NVMe != nil {
			for _, b := range nvmeBits {
				if a.NVMe.Critical&b.bit != 0 {
					what, rank = append(what, b.text), rank+100*b.bit
				}
			}
			if a.NVMe.Media > 0 {
				what = append(what, fmt.Sprintf("%d media error(s), data it could not read or write correctly", a.NVMe.Media))
				rank += bits.Len64(uint64(a.NVMe.Media))
			}
		}
		if len(what) == 0 {
			continue
		}
		name := strings.TrimSpace(d.Model + " " + d.Serial)
		r.Items = append(r.Items, Item{Key: key, Title: "Disk " + cmp.Or(name, d.Name) + " needs attention", Level: levelError, Rank: rank,
			Happened: fmt.Sprintf("%s, now /dev/%s: %s.", cmp.Or(name, "A disk that gives no model or serial number"), d.Name, strings.Join(what, "; ")),
			Why:      "Files on it may be lost.",
			Do:       "See that the backup is current and plan to replace the drive (details: smartctl -a /dev/" + d.Name + " in a terminal)."})
	}
	r.Absent = func(key string) Outcome {
		switch {
		case examined[key]:
			return Well
		case listed[key]:
			return Unknown
		}
		return Removed
	}
	return r, trouble
}

// ---- ZFS

type zpool struct {
	name, health string
	capacity     int
}

// zpools lists the imported pools; loaded is false when there is no ZFS here.
func zpools(ctx context.Context) (list []zpool, loaded bool, err error) {
	out, code, err := run(ctx, "zpool", "list", "-H", "-p", "-o", "name,health,capacity")
	if missing(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if code != 0 {
		return nil, false, fmt.Errorf("zpool list failed with status %d (is the ZFS driver loaded?)", code)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\t")
		if line == "" {
			continue
		}
		if len(f) != 3 {
			return nil, false, fmt.Errorf("zpool list gave a line that is not understood: %q", line)
		}
		c, _ := strconv.Atoi(strings.TrimSuffix(f[2], "%"))
		list = append(list, zpool{f[0], f[1], c})
	}
	return list, true, nil
}

// zfsErrors reads the error counters and the data error line of zpool status -p.
func zfsErrors(status string) (count uint64, data bool) {
	table := false
	for _, line := range strings.Split(status, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) >= 5 && f[0] == "NAME" && f[1] == "STATE":
			table = true
		case strings.HasPrefix(line, "errors:"):
			table = false
			data = !strings.HasPrefix(line, "errors: No known data errors")
		case table && len(f) >= 5:
			for _, n := range f[2:5] {
				v, err := strconv.ParseUint(n, 10, 64)
				if err == nil {
					count += min(v, 1<<50)
				}
			}
		}
	}
	return count, data
}

func zfs(ctx context.Context, s *State) (Result, error) {
	list, _, err := zpools(ctx)
	var r Result
	if err != nil {
		return r, err // nothing is known: not even that a pool is gone
	}
	present, fine := map[string]bool{}, map[string]bool{}
	var trouble error
	for _, p := range list {
		present[p.name] = true
		if !slices.Contains(s.ZFS, p.name) {
			s.ZFS = append(s.ZFS, p.name)
		}
		out, code, serr := run(ctx, "zpool", "status", "-p", p.name)
		if serr == nil && code != 0 {
			serr = fmt.Errorf("zpool status failed with status %d", code)
		}
		count, data := zfsErrors(string(out))
		severity := 2
		switch p.health {
		case "ONLINE":
			severity = 0
		case "DEGRADED":
			severity = 1
		}
		if serr != nil {
			trouble = fmt.Errorf("%s: %w", p.name, serr)
			if severity == 0 {
				continue
			}
		}
		if severity == 0 && count == 0 && !data {
			fine["zfs:"+p.name] = true
			continue
		}
		i := Item{Key: "zfs:" + p.name, Title: "ZFS pool " + p.name + " has errors", Level: levelWarning,
			Rank:     1000*severity + bits.Len64(count),
			Happened: fmt.Sprintf("Pool %s is %s with %d read, write or checksum error(s).", p.name, p.health, count),
			Why:      "A drive, cable or controller gave wrong data; ZFS repaired what it had a second copy of.",
			Do:       "Run zpool status -v " + p.name + " and check the named drive."}
		if severity > 0 {
			i.Title, i.Level = "ZFS pool "+p.name+" is "+strings.ToLower(p.health), levelError
			i.Why = "A drive is missing or failing; another failure can lose data."
		}
		if data {
			i.Level, i.Rank = levelError, i.Rank+500
			i.Happened += " Some files are damaged."
			i.Do = "Run zpool status -v " + p.name + " for their names and restore them from a backup."
		}
		r.Items = append(r.Items, i)
	}
	for _, name := range s.ZFS {
		if present[name] {
			continue
		}
		r.Items = append(r.Items, Item{Key: "zfs:" + name + ":gone", Title: "ZFS pool " + name + " is missing", Level: levelError, Confirm: 2,
			Happened: "Pool " + name + " was here before and is not imported now.",
			Why:      "Its files and whatever uses them are not available.",
			Do:       "Check its drives and run zpool import. Removed on purpose: press Ignore on the Server Checkup page."})
	}
	r.Absent = func(key string) Outcome {
		if name, gone := strings.CutSuffix(strings.TrimPrefix(key, "zfs:"), ":gone"); gone {
			if present[name] {
				return Well
			}
			return Unknown
		}
		if fine[key] {
			return Well
		}
		return Unknown
	}
	return r, trouble
}

// pool is an entry of MOS's pool list.
type pool struct {
	Name      string `json:"name"`
	Automount bool   `json:"automount"`
}

func pools() ([]pool, error) {
	b, err := os.ReadFile(poolsFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var list []pool
	if err == nil {
		err = json.Unmarshal(b, &list)
	}
	if err != nil {
		return nil, fmt.Errorf("MOS's pool list %s cannot be read: %w", poolsFile, err)
	}
	return list, nil
}

// fill warns for ZFS pools that MOS does not know: for its own pools MOS does that.
func fill(ctx context.Context, percent int) (Result, error) {
	own, err := pools()
	if err != nil {
		return Result{}, err
	}
	list, _, err := zpools(ctx)
	if err != nil {
		return Result{}, err
	}
	var r Result
	below := map[string]bool{}
	present := map[string]bool{}
	for _, p := range list {
		if slices.ContainsFunc(own, func(o pool) bool { return o.Name == p.name }) {
			continue
		}
		present["fill:"+p.name] = true
		if p.capacity < percent {
			below["fill:"+p.name] = p.capacity < percent-2 // no flapping at the line
			continue
		}
		r.Items = append(r.Items, Item{Key: "fill:" + p.name, Title: "Pool " + p.name + " is nearly full", Level: levelWarning,
			Happened: fmt.Sprintf("ZFS pool %s is %d%% full (warning from %d%%).", p.name, p.capacity, percent),
			Why:      "A full pool stops programs writing, and ZFS slows down well before that.",
			Do:       "Delete or move files, or old snapshots."})
	}
	r.Absent = func(key string) Outcome {
		switch {
		case below[key]:
			return Well
		case present[key]:
			return Unknown
		}
		return Gone
	}
	return r, nil
}

// ---- mounts, Btrfs

var octal = regexp.MustCompile(`\\[0-7]{3}`)

type mount struct{ target, fstype string }

func mounts() ([]mount, error) {
	b, err := os.ReadFile(mountsFile)
	if err != nil {
		return nil, err
	}
	var list []mount
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		t := octal.ReplaceAllStringFunc(f[1], func(o string) string {
			n, _ := strconv.ParseUint(o[1:], 8, 8)
			return string([]byte{byte(n)})
		})
		list = append(list, mount{t, f[2]})
	}
	return list, nil
}

var (
	fsUUID        = regexp.MustCompile(`uuid: ([0-9a-fA-F-]{36})`)
	deviceMissing = regexp.MustCompile(`(?m)Some devices missing|MISSING\s*$`)
)

func btrfs(ctx context.Context) (Result, error) {
	list, err := mounts()
	if err != nil {
		return Result{}, err
	}
	slices.SortStableFunc(list, func(a, b mount) int { return len(a.target) - len(b.target) })
	var r Result
	seen, fine := map[string]bool{}, map[string]bool{}
	var trouble error
	for _, m := range list {
		if m.fstype != "btrfs" || !strings.HasPrefix(m.target, "/mnt/") {
			continue
		}
		show, code, err := run(ctx, "btrfs", "filesystem", "show", m.target)
		uuid := fsUUID.FindStringSubmatch(string(show))
		if err != nil || code != 0 || uuid == nil {
			trouble = errors.Join(fmt.Errorf("btrfs filesystem show %s failed (status %d)", m.target, code), err)
			continue
		}
		key := "btrfs:" + uuid[1]
		if seen[key] {
			continue
		}
		seen[key] = true
		gone := deviceMissing.Match(show)
		out, code, err := run(ctx, "btrfs", "device", "stats", m.target)
		unread := err != nil || code != 0
		if unread {
			trouble = errors.Join(fmt.Errorf("btrfs device stats %s failed (status %d)", m.target, code), err)
			if !gone {
				continue
			}
			out = nil // a missing drive is said all the same
		}
		var count uint64
		for _, line := range strings.Split(string(out), "\n") {
			if f := strings.Fields(line); len(f) == 2 {
				v, err := strconv.ParseUint(f[1], 10, 64)
				if err == nil {
					count += min(v, 1<<50)
				}
			}
		}
		if count == 0 && !gone {
			fine[key] = true
			continue
		}
		name := filepath.Base(m.target)
		i := Item{Key: key, Title: "Btrfs pool " + name + " has errors", Level: levelWarning, Rank: bits.Len64(count),
			Happened: fmt.Sprintf("%s has %d device error(s) counted.", m.target, count),
			Why:      "A drive, cable or controller failed to read or write correctly.",
			Do:       "Check the drive; btrfs device stats " + m.target + " names it, and -z resets the counts once it is fixed."}
		if gone {
			i.Title, i.Level, i.Rank = "Btrfs pool "+name+" misses a drive", levelError, i.Rank+1000
			i.Happened = fmt.Sprintf("%s runs with a device missing; %d device error(s) counted.", m.target, count)
			i.Why = "Another failure can lose data."
			if unread {
				i.Happened = m.target + " runs with a device missing; its error counts could not be read."
			}
		}
		r.Items = append(r.Items, i)
	}
	r.Absent = func(key string) Outcome {
		if fine[key] {
			return Well
		}
		return Unknown // not mounted: the mount check speaks of that
	}
	return r, trouble
}

func mounted(context.Context) (Result, error) {
	own, err := pools()
	if err != nil {
		return Result{}, err
	}
	list, err := mounts()
	if err != nil {
		return Result{}, err
	}
	var r Result
	want, there := map[string]bool{}, map[string]bool{}
	for _, p := range own {
		if !p.Automount || p.Name == "" || strings.ContainsAny(p.Name, "/") {
			continue
		}
		key := "mount:" + clean(p.Name)
		want[key] = true
		if slices.ContainsFunc(list, func(m mount) bool { return m.target == "/mnt/"+p.Name }) {
			there[key] = true
			continue
		}
		if uptime().Minutes() < 5 {
			continue // MOS may still be mounting
		}
		r.Items = append(r.Items, Item{Key: key, Title: "Pool " + p.Name + " is not mounted", Level: levelError, Confirm: 2,
			Happened: "Pool " + p.Name + " should be mounted at start and /mnt/" + p.Name + " is not.",
			Why:      "Its files are not available, and programs may write to memory in their place.",
			Do:       "Open the Pools page, check its drives and mount it."})
	}
	r.Absent = func(key string) Outcome {
		switch {
		case there[key]:
			return Well
		case want[key]:
			return Unknown
		}
		return Gone
	}
	return r, nil
}

// ---- containers

type inspected struct {
	Name  string
	State struct {
		Status   string
		ExitCode int
		Health   *struct{ Status string }
	}
	HostConfig struct{ RestartPolicy struct{ Name string } }
}

func enabled(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	var c struct{ Enabled bool }
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil {
		return false, fmt.Errorf("%s cannot be read: %w", path, err)
	}
	return c.Enabled, nil
}

func containers(ctx context.Context) (Result, error) {
	on, err := enabled(dockerConf)
	if err != nil {
		return Result{}, err
	}
	if !on {
		return Result{Absent: func(string) Outcome { return Gone }}, nil
	}
	out, code, err := run(ctx, "docker", "ps", "-a", "-q")
	if err == nil && code != 0 {
		err = fmt.Errorf("Docker is switched on and does not answer (status %d)", code)
	}
	if err != nil {
		return Result{}, err
	}
	var all []inspected
	if ids := strings.Fields(string(out)); len(ids) > 0 {
		out, code, err = run(ctx, "docker", append([]string{"inspect", "--type", "container"}, ids...)...)
		if err == nil && code != 0 {
			err = fmt.Errorf("docker inspect failed with status %d", code)
		}
		if err == nil {
			err = json.Unmarshal(out, &all)
		}
		if err != nil {
			return Result{}, err
		}
	}
	auto := map[string]bool{}
	b, err := os.ReadFile(autostarts)
	var list []struct {
		Name      string
		Autostart bool
	}
	if err == nil {
		err = json.Unmarshal(b, &list)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Result{}, fmt.Errorf("MOS's autostart list cannot be read: %w", err)
	}
	for _, c := range list {
		auto[c.Name] = c.Autostart
	}
	var r Result
	exists, fine := map[string]bool{}, map[string]bool{}
	for _, c := range all {
		name := strings.TrimPrefix(c.Name, "/")
		key := "container:" + name
		exists[key] = true
		policy := c.HostConfig.RestartPolicy.Name
		wanted := auto[name] || policy == "always" || policy == "unless-stopped" ||
			policy == "on-failure" && c.State.ExitCode != 0
		stopped := slices.Contains([]string{"exited", "dead", "restarting", "created"}, c.State.Status)
		sick := c.State.Status == "running" && c.State.Health != nil && c.State.Health.Status == "unhealthy"
		i := Item{Key: key, Level: levelWarning, Confirm: 2, Rank: 1, Why: "What it provides is not available.",
			Do: "Look at its log on the Docker page. Stopped on purpose: press Ignore on the Server Checkup page."}
		switch {
		case wanted && stopped:
			i.Title = "Container " + name + " is not running"
			i.Happened = fmt.Sprintf("%s is meant to run and is %s (exit status %d).", name, c.State.Status, c.State.ExitCode)
		case sick:
			i.Title, i.Rank = "Container "+name+" is unhealthy", 1
			i.Happened = name + " runs, but its own health check fails."
		default:
			// Well only when it runs and its health check, if any, has passed.
			switch {
			case c.State.Status == "running" && (c.State.Health == nil || c.State.Health.Status == "healthy"):
				fine[key] = true
			case stopped && !wanted:
				delete(exists, key) // not meant to run any more: nothing to say
			}
			continue
		}
		r.Items = append(r.Items, i)
	}
	r.Absent = func(key string) Outcome {
		switch {
		case fine[key]:
			return Well
		case exists[key]:
			return Unknown
		}
		return Gone
	}
	return r, nil
}

// ---- UPS monitoring

// running says whether the server itself runs a process of this name. One of the
// same name inside a container (another mount namespace than process 1) does not count.
func running(name string) (bool, error) {
	list, err := filepath.Glob(filepath.Join(procDir, "[0-9]*", "comm"))
	if err != nil || len(list) == 0 {
		return false, errors.Join(errors.New("the process list cannot be read"), err)
	}
	host, err := os.Readlink(filepath.Join(procDir, "1", "ns", "mnt"))
	if err != nil {
		return false, fmt.Errorf("the process list cannot be read: %w", err)
	}
	for _, f := range list {
		if b, err := os.ReadFile(f); err == nil && strings.TrimSpace(string(b)) == name {
			if ns, err := os.Readlink(filepath.Join(filepath.Dir(f), "ns", "mnt")); err == nil && ns == host {
				return true, nil
			}
		}
	}
	return false, nil
}

// ups says when monitoring itself is not running. A UPS that stops answering
// is reported by MOS already.
func ups(context.Context) (Result, error) {
	b, err := os.ReadFile(nutConf)
	var c struct {
		Enabled bool
		Mode    string
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	} else if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil {
		return Result{}, fmt.Errorf("the UPS settings %s cannot be read: %w", nutConf, err)
	}
	if !c.Enabled {
		return Result{Absent: func(string) Outcome { return Gone }}, nil
	}
	want := []string{"upsmon"}
	if c.Mode != "netclient" {
		want = append(want, "upsd")
	}
	var dead []string
	for _, n := range want {
		ok, err := running(n)
		if err != nil {
			return Result{}, err
		}
		if !ok {
			dead = append(dead, n)
		}
	}
	r := Result{Absent: func(string) Outcome { return Well }}
	if len(dead) > 0 {
		r.Items = []Item{{Key: "ups:monitor", Title: "UPS monitoring is not running", Level: levelError, Confirm: 2,
			Happened: "UPS monitoring is switched on, but " + strings.Join(dead, " and ") + " is not running.",
			Why:      "A power cut would not shut the server down in time.",
			Do:       "Switch UPS monitoring off and on again in MOS's settings, which starts it anew."}}
	}
	return r, nil
}
