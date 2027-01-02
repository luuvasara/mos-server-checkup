// Running virtual machines that no guest agent answers in.
package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"strings"
)

// agentChannel is the name libvirt looks for: the line between the server and the agent.
const agentChannel = "org.qemu.guest_agent.0"

const agentGuide = "https://github.com/luuvasara/mos-server-checkup#the-guest-agent-of-a-virtual-machine"

const installAgent = "Debian, Ubuntu: sudo apt install qemu-guest-agent. Fedora, RHEL: sudo dnf install qemu-guest-agent. " +
	`Windows: guest-agent\qemu-ga-x86_64.msi on the VirtIO ISO (Settings, VM service). ` +
	"Each step: " + agentGuide

func init() {
	register(Rule{
		ID: "vm_agent", Level: levelAdvice,
		Title: "No guest agent answers in a virtual machine",
		Why: "Without it, shutting down relies on the power button, which a system may ignore, " +
			"and a snapshot cannot first have the files written out.",
		Fix:    "Install the agent in the virtual machine. " + installAgent,
		Link:   "/vm",
		Source: "https://wiki.libvirt.org/Qemu_guest_agent.html",
		Find:   findAgents,
		Tests: []Case{
			{Name: "no answer", Files: libvirtRuns, Commands: map[string]string{"virsh list --all --name": "a\n", "virsh list --name --state-running": "a\n",
				"virsh dumpxml a": agentXML(" state='disconnected'")}, Want: "No guest agent is connected in the virtual machine a."},
			{Name: "it answers", Files: libvirtRuns, Commands: map[string]string{"virsh list --all --name": "a\n", "virsh list --name --state-running": "a\n",
				"virsh dumpxml a": agentXML(" state='connected'")}},
			{Name: "stopped in between: libvirt gives no state", Files: libvirtRuns, Commands: map[string]string{"virsh list --all --name": "a\n", "virsh list --name --state-running": "a\n",
				"virsh dumpxml a": agentXML("")}},
			{Name: "another channel is not the agent's", Files: libvirtRuns, Commands: map[string]string{"virsh list --all --name": "a\n", "virsh list --name --state-running": "a\n",
				"virsh dumpxml a": "<domain><devices><channel type='spicevmc'><target type='virtio' name='com.redhat.spice.0' state='connected'/></channel></devices></domain>"},
				Want: "has no connection for a guest agent"},
			{Name: "switched off", Files: libvirtRuns, Commands: map[string]string{"virsh list --all --name": "a\n", "virsh list --name --state-running": "\n"}},
		},
	})
}

var libvirtRuns = map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/7/comm": "libvirtd", "proc/7/ns/mnt": ""}

func agentXML(state string) string {
	return "<domain><devices><channel type='unix'><target type='virtio' name='" + agentChannel + "'" + state + "/></channel></devices></domain>"
}

func findAgents(ctx context.Context) ([]Found, error) {
	on, err := running("libvirtd")
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, errTooEarly // the service is off: nothing is known of any of them
	}
	all, err := guests(ctx)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	out, err := output(ctx, "virsh", "list", "--name", "--state-running")
	if err != nil {
		return nil, err
	}
	up := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		up[strings.TrimSpace(line)] = true
	}
	// Only one that runs can be judged; one that was deleted is gone, not well.
	known := absent{}
	var found []Found
	for _, vm := range all {
		id := vmID(vm)
		key := "vm_agent:" + id
		known[key] = Unknown
		if !up[vm] {
			continue
		}
		out, err := output(ctx, "virsh", "dumpxml", vm)
		if err != nil {
			return nil, err
		}
		var domain struct {
			Targets []struct {
				Name  string `xml:"name,attr"`
				State string `xml:"state,attr"`
			} `xml:"devices>channel>target"`
		}
		if err := xml.Unmarshal([]byte(out), &domain); err != nil {
			return nil, fmt.Errorf("the definition of a virtual machine cannot be read: %w", err)
		}
		state, channel := "", false
		for _, t := range domain.Targets {
			if t.Name == agentChannel {
				state, channel = t.State, true
			}
		}
		switch {
		case !channel:
			found = append(found, Found{ID: id, Title: "Virtual machine " + vm + ": no connection for a guest agent",
				What: "The virtual machine " + vm + " has no connection for a guest agent, so one installed in it cannot be reached.",
				Do: "On the VM page choose Edit VM, turn on Guest agent and save, then shut the virtual machine down and start it. " +
					"Is there no such switch, the README says what to do. After that install the agent in it. " + installAgent,
				Sources: agentSources, Confirm: 3})
		case state == "connected":
			known[key] = Well
		case state == "disconnected":
			found = append(found, Found{ID: id, Title: "Virtual machine " + vm + ": no guest agent answers",
				What: "No guest agent is connected in the virtual machine " + vm + ".", Sources: agentSources,
				Announce: true, Confirm: 3})
		}
	}
	return found, known
}

// vmID tells apart virtual machines whose names differ only in characters a key
// leaves out, ex. "a b" and "a/b".
func vmID(name string) string {
	id := clean(name)
	if id == name {
		return id
	}
	return fmt.Sprintf("%s-%08x", id, crc32.ChecksumIEEE([]byte(name)))
}

var agentSources = []Ref{
	{Name: "every step", URL: agentGuide},
	{Name: "VirtIO ISO", URL: "https://github.com/virtio-win/virtio-win-pkg-scripts/blob/master/README.md"},
	{Name: "Windows, with pictures", URL: "https://pve.proxmox.com/wiki/Qemu-guest-agent#Windows"},
	{Name: "Debian package", URL: "https://packages.debian.org/stable/qemu-guest-agent"},
	{Name: "Ubuntu package", URL: "https://packages.ubuntu.com/search?keywords=qemu-guest-agent&searchon=names"},
	{Name: "Fedora package", URL: "https://packages.fedoraproject.org/pkgs/qemu/qemu-guest-agent/"},
	{Name: "libvirt", URL: "https://wiki.libvirt.org/Qemu_guest_agent.html"},
}
