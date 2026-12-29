// Virtual machines that start by themselves need more memory than there is.
package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

func init() {
	register(Rule{
		ID: "vm_memory", Level: levelWarning,
		Title: "Virtual machines need more memory than there is",
		Why:   "The ones that start by themselves cannot all have their memory, so one fails to start or the system ends a program.",
		Fix:   "Give them less memory, or switch autostart off for some.",
		Link:  "/vm",
		Find: func(ctx context.Context) ([]Found, error) {
			vms, err := guests(ctx)
			if err != nil || len(vms) == 0 {
				return nil, err
			}
			var sum uint64 // KiB
			count := 0
			for _, vm := range vms {
				out, err := output(ctx, "virsh", "dominfo", vm)
				if err != nil {
					return nil, err
				}
				var max uint64
				auto := false
				for _, line := range strings.Split(out, "\n") {
					k, v, _ := strings.Cut(line, ":")
					switch f := strings.Fields(v); {
					case k == "Max memory" && len(f) > 0:
						max, err = strconv.ParseUint(f[0], 10, 64)
						if err != nil {
							return nil, err
						}
					case k == "Autostart":
						auto = strings.TrimSpace(v) == "enable"
					}
				}
				if auto {
					sum, count = sum+max, count+1
				}
			}
			info, err := numbers(onServer("/proc/meminfo"))
			if err != nil {
				return nil, err
			}
			if total := info["MemTotal:"]; total > 0 && sum > total {
				return []Found{{What: fmt.Sprintf("%d virtual machines start by themselves with %s together; the server has %s.", count, amount(sum*1024), amount(total*1024))}}, nil
			}
			return nil, nil
		},
		Tests: []Case{
			{Name: "too much", Files: map[string]string{"proc/meminfo": "MemTotal: 8388608 kB\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/7/comm": "libvirtd", "proc/7/ns/mnt": ""},
				Commands: map[string]string{"virsh list --all --name": "a\nb\n", "virsh dominfo a": "Max memory:     6291456 KiB\nAutostart:      enable\n",
					"virsh dominfo b": "Max memory:     4194304 KiB\nAutostart:      enable\n"}, Want: "10.0 GB together"},
			{Name: "one is started by hand", Files: map[string]string{"proc/meminfo": "MemTotal: 8388608 kB\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/7/comm": "libvirtd", "proc/7/ns/mnt": ""},
				Commands: map[string]string{"virsh list --all --name": "a\nb\n", "virsh dominfo a": "Max memory:     6291456 KiB\nAutostart:      enable\n",
					"virsh dominfo b": "Max memory:     4194304 KiB\nAutostart:      disable\n"}},
		},
	})
}
