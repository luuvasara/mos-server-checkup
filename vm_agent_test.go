package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// What becomes of a told finding: a machine that is off is not judged, one that
// was deleted is closed without "well again", one that answers is well.
func TestAgentFindingWhenTheMachineChanges(t *testing.T) {
	r := Rule{}
	for _, one := range rules {
		if one.ID == "vm_agent" {
			r = one
		}
	}
	all := "virsh list --all --name"
	up := "virsh list --name --state-running"
	for name, c := range map[string]struct {
		commands map[string]string
		files    map[string]string
		want     Outcome
	}{
		"off":            {map[string]string{all: "a\n", up: "\n"}, libvirtRuns, Unknown},
		"deleted":        {map[string]string{all: "b\n", up: "\n"}, libvirtRuns, Gone},
		"answers":        {map[string]string{all: "a\n", up: "a\n", "virsh dumpxml a": agentXML(" state='connected'")}, libvirtRuns, Well},
		"just stopped":   {map[string]string{all: "a\n", up: "a\n", "virsh dumpxml a": agentXML("")}, libvirtRuns, Unknown},
		"libvirt is off": {nil, map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": ""}, Unknown},
	} {
		var got Result
		one := r
		one.Find = func(ctx context.Context) ([]Found, error) { return r.Find(ctx) }
		_, _ = runCase(t, Rule{Find: func(ctx context.Context) ([]Found, error) {
			var err error
			got, err = one.check().run(ctx)
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			return nil, nil
		}}, Case{Name: name, Files: c.files, Commands: c.commands})
		if len(got.Items) != 0 || got.Absent("vm_agent:a") != c.want {
			t.Errorf("%s: items %v, outcome %v, want %v", name, got.Items, got.Absent("vm_agent:a"), c.want)
		}
	}
}

// Two names that differ only in characters a key leaves out are two findings.
func TestAgentFindingsOfSimilarNames(t *testing.T) {
	commands := map[string]string{"virsh list --all --name": "a b\na/b\na-b\n", "virsh list --name --state-running": "a b\na/b\na-b\n"}
	for _, vm := range []string{"a b", "a/b", "a-b"} {
		commands["virsh dumpxml "+vm] = agentXML(" state='disconnected'")
	}
	_, _ = runCase(t, Rule{Find: func(ctx context.Context) ([]Found, error) {
		for _, r := range rules {
			if r.ID != "vm_agent" {
				continue
			}
			got, err := r.check().run(ctx)
			keys := map[string]bool{}
			for _, i := range got.Items {
				keys[i.Key] = true
			}
			if err != nil || len(got.Items) != 3 || len(keys) != 3 || !keys["vm_agent:a-b"] {
				t.Errorf("items %v, keys %v, %v", got.Items, keys, err)
			}
		}
		return nil, nil
	}}, Case{Files: libvirtRuns, Commands: commands})
}

// The whole instruction reaches the notification: MOS reads 1024 bytes.
func TestAgentMessageIsNotCut(t *testing.T) {
	_, _ = runCase(t, Rule{Find: func(ctx context.Context) ([]Found, error) {
		for _, r := range rules {
			if r.ID != "vm_agent" {
				continue
			}
			got, err := r.check().run(ctx)
			if err != nil || len(got.Items) != 1 {
				t.Fatalf("%v %v", got.Items, err)
			}
			i := got.Items[0]
			if !i.Announce || i.Confirm != 3 {
				t.Errorf("told %v after %d checks", i.Announce, i.Confirm)
			}
			b, err := encode(i.Title, i.Happened+" "+i.Why+" "+i.Do, priority(i.Level))
			var m struct{ Message string }
			if err == nil {
				err = json.Unmarshal(b, &m)
			}
			if err != nil || len(b) > 1024 || !strings.Contains(m.Message, agentGuide+" ") {
				t.Errorf("%d bytes, %v: %s", len(b), err, b)
			}
		}
		return nil, nil
	}}, Case{Files: libvirtRuns, Commands: map[string]string{"virsh list --all --name": "my-home-assistant-server\n", "virsh list --name --state-running": "my-home-assistant-server\n",
		"virsh dumpxml my-home-assistant-server": agentXML(" state='disconnected'")}})
}
