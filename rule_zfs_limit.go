// No limit on the memory ZFS may use, on a server with virtual machines.
package main

import (
	"context"
	"errors"
	"io/fs"
	"strings"
)

func init() {
	register(Rule{
		ID: "zfs_limit", Level: levelAdvice,
		Title:  "ZFS may use nearly all memory",
		Why:    "ZFS keeps data it has read in memory. It gives it back when asked, but a virtual machine that starts and takes its memory at once can find none free.",
		Fix:    "Set a limit (zfs_arc_max), ex. with a plugin for it from the MOS Hub.",
		Link:   "/mosHub",
		Source: "https://openzfs.github.io/openzfs-docs/man/master/4/zfs.4.html",
		Find: func(ctx context.Context) ([]Found, error) {
			b, err := read("/sys/module/zfs/parameters/zfs_arc_max")
			if errors.Is(err, fs.ErrNotExist) || err == nil && strings.TrimSpace(string(b)) != "0" {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			vms, err := guests(ctx)
			if err != nil || len(vms) == 0 {
				return nil, err
			}
			return []Found{{What: "No limit is set, and virtual machines are defined here."}}, nil
		},
		Tests: []Case{
			{Name: "no limit, a virtual machine", Files: map[string]string{"sys/module/zfs/parameters/zfs_arc_max": "0\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/7/comm": "libvirtd", "proc/7/ns/mnt": ""},
				Commands: map[string]string{"virsh list --all --name": "desktop\n"}, Want: "No limit is set"},
			{Name: "limit set", Files: map[string]string{"sys/module/zfs/parameters/zfs_arc_max": "4294967296\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/7/comm": "libvirtd", "proc/7/ns/mnt": ""},
				Commands: map[string]string{"virsh list --all --name": "desktop\n"}},
			{Name: "no virtual machines", Files: map[string]string{"sys/module/zfs/parameters/zfs_arc_max": "0\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/7/comm": "libvirtd", "proc/7/ns/mnt": ""},
				Commands: map[string]string{"virsh list --all --name": "\n"}},
			{Name: "no ZFS"},
		},
	})
}
