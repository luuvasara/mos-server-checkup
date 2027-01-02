package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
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

// Findings that name sources of their own stay from check to check and are told
// once; only those of a plugin list go when that list is switched off.
func TestFindingWithSourcesStays(t *testing.T) {
	old := rules
	t.Cleanup(func() { rules = old })
	rules = []Rule{{ID: "vm_agent", Level: levelAdvice, Title: "made up", Find: func(context.Context) ([]Found, error) {
		return []Found{{ID: "told", Title: "Told one", What: "x", Sources: agentSources, Announce: true, Confirm: 3},
			{ID: "shown", Title: "Shown one", What: "x", Sources: agentSources, Confirm: 3}}, nil
	}}}
	b := newBox(t)
	b.write(filepath.Join(pluginDir, "settings.json"), `{"notices_mos":false,"notices_luuvasara":false,"disks":false,"pools":false,"containers":false,"jobs":false,"ups":false,"space":false,"configuration":true}`)
	b.checks(8)
	if n := b.about("Told one"); n != 1 || len(b.sent) != 1 {
		t.Errorf("told %d times: %q", n, b.sent)
	}
	var out bytes.Buffer
	if err := status(&out); err != nil {
		t.Fatal(err)
	}
	var page struct{ Items []Item }
	if err := json.Unmarshal(out.Bytes(), &page); err != nil || len(page.Items) != 2 {
		t.Errorf("on the page: %v, %v", page.Items, err)
	}
}
