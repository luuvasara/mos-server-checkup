// A ZFS pool that has not been read through for months.
package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

func init() {
	register(Rule{
		ID: "pool_read", Level: levelAdvice,
		Title:  "A ZFS pool has not been read through for months",
		Why:    "A scrub reads everything and checks it, so damage on a rarely read file is found while a good copy may still exist.",
		Fix:    "Start one on a quiet evening (zpool scrub NAME), and set up a regular one. MOS schedules this for Btrfs pools, not for ZFS.",
		Link:   "/pools",
		Source: "https://openzfs.github.io/openzfs-docs/man/master/8/zpool-scrub.8.html",
		Find: func(ctx context.Context) ([]Found, error) {
			list, err := output(ctx, "zpool", "list", "-H", "-o", "name")
			if missing(err) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			var found []Found
			for _, pool := range strings.Fields(list) {
				status, err := output(ctx, "zpool", "status", pool)
				if err != nil {
					return nil, err
				}
				scan := ""
				for _, line := range strings.Split(status, "\n") {
					if l, ok := strings.CutPrefix(strings.TrimSpace(line), "scan: "); ok {
						scan = l
					}
				}
				switch {
				case scan == "" || scan == "none requested":
					found = append(found, Found{ID: pool, What: "Pool " + pool + " shows no scrub yet."})
				case strings.HasPrefix(scan, "scrub repaired"):
					_, on, _ := strings.Cut(scan, " errors on ")
					at, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", on, time.Local)
					if err != nil {
						return nil, errors.New("the date of the last scrub of " + pool + " is not understood")
					}
					if clockNow().Sub(at) > 90*24*time.Hour {
						found = append(found, Found{ID: pool, What: "Pool " + pool + " was last read through on " + at.Format("2 January 2006") + "."})
					}
				case strings.HasPrefix(scan, "scrub paused since "):
					at, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.TrimPrefix(scan, "scrub paused since "), time.Local)
					if err != nil {
						return nil, errors.New("the date of the paused scrub of " + pool + " is not understood")
					}
					if clockNow().Sub(at) > 90*24*time.Hour {
						found = append(found, Found{ID: pool, What: "The scrub of pool " + pool + " has been paused since " + at.Format("2 January 2006") + "."})
					}
				case strings.HasPrefix(scan, "scrub canceled"):
					found = append(found, Found{ID: pool, What: "The last scrub of pool " + pool + " was stopped before its end."})
				}
			}
			return found, nil
		},
		Tests: []Case{
			{Name: "never", Commands: map[string]string{"zpool list -H -o name": "tank\n", "zpool status tank": "  pool: tank\n state: ONLINE\n"}, Want: "shows no scrub"},
			{Name: "long ago", Commands: map[string]string{"zpool list -H -o name": "tank\n",
				"zpool status tank": "  scan: scrub repaired 0B in 00:10:00 with 0 errors on Sun Jan  5 01:00:00 2025\n"}, Want: "last read through on 5 January 2025"},
			{Name: "running now", Commands: map[string]string{"zpool list -H -o name": "tank\n", "zpool status tank": "  scan: scrub in progress since Sun Jan  5 01:00:00 2025\n"}},
			{Name: "paused for months", Commands: map[string]string{"zpool list -H -o name": "tank\n", "zpool status tank": "  scan: scrub paused since Sun Jan  5 01:00:00 2025\n\tscrub started on Sun Jan  5 00:00:00 2025\n"}, Want: "paused since 5 January 2025"},
			{Name: "paused today", Commands: map[string]string{"zpool list -H -o name": "tank\n", "zpool status tank": "  scan: scrub paused since " + time.Now().Format("Mon Jan _2 15:04:05 2006") + "\n"}},
			{Name: "stopped", Commands: map[string]string{"zpool list -H -o name": "tank\n", "zpool status tank": "  scan: scrub canceled on Sun Jan  5 01:00:00 2025\n"}, Want: "stopped before its end"},
			{Name: "no ZFS"},
		},
	})
}
