// Virtual machines that start by themselves need more memory than there is.
package main

import (
	"context"
	"encoding/xml"
	"fmt"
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
				auto := false
				for _, line := range strings.Split(out, "\n") {
					k, v, _ := strings.Cut(line, ":")
					if k == "Autostart" {
						auto = strings.TrimSpace(v) == "enable"
					}
				}
				if !auto {
					continue
				}
				// What it gets at its next start: a running one shows its old size.
				out, err = output(ctx, "virsh", "dumpxml", "--inactive", vm)
				if err != nil {
					return nil, err
				}
				var domain struct {
					Memory uint64 `xml:"memory"` // libvirt writes KiB
				}
				if err := xml.Unmarshal([]byte(out), &domain); err != nil {
					return nil, fmt.Errorf("the definition of a virtual machine cannot be read: %w", err)
				}
				sum, count = sum+domain.Memory, count+1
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
					"virsh dominfo b": "Max memory:     4194304 KiB\nAutostart:      enable\n", "virsh dumpxml --inactive a": "<domain><memory unit='KiB'>6291456</memory></domain>",
					"virsh dumpxml --inactive b": "<domain><memory unit='KiB'>4194304</memory></domain>"}, Want: "10.0 GB together"},
			{Name: "one is started by hand", Files: map[string]string{"proc/meminfo": "MemTotal: 8388608 kB\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/7/comm": "libvirtd", "proc/7/ns/mnt": ""},
				Commands: map[string]string{"virsh list --all --name": "a\nb\n", "virsh dominfo a": "Max memory:     6291456 KiB\nAutostart:      enable\n",
					"virsh dominfo b": "Max memory:     4194304 KiB\nAutostart:      disable\n", "virsh dumpxml --inactive a": "<domain><memory unit='KiB'>6291456</memory></domain>",
					"virsh dumpxml --inactive b": "<domain><memory unit='KiB'>4194304</memory></domain>"}},
			{Name: "made smaller, still running with the old size", Files: map[string]string{"proc/meminfo": "MemTotal: 8388608 kB\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/7/comm": "libvirtd", "proc/7/ns/mnt": ""},
				Commands: map[string]string{"virsh list --all --name": "a\n", "virsh dominfo a": "Max memory:     16777216 KiB\nAutostart:      enable\n",
					"virsh dumpxml --inactive a": "<domain><memory unit='KiB'>4194304</memory></domain>"}},
		},
	})
}
