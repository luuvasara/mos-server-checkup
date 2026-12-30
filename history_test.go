package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// list is what the page is given.
func (b *box) list() (messages []Message, warnings []string, note string) {
	b.t.Helper()
	var out bytes.Buffer
	if err := status(&out); err != nil {
		b.t.Fatal(err)
	}
	var a struct {
		Messages []Message
		Warnings []string
		Note     string `json:"messages_note"`
	}
	if err := json.Unmarshal(out.Bytes(), &a); err != nil {
		b.t.Fatal(err)
	}
	return a.Messages, a.Warnings, a.Note
}

// stands expects the list, newest first, as "state key".
func (b *box) stands(want ...string) []Message {
	b.t.Helper()
	list, _, _ := b.list()
	var got []string
	for _, m := range list {
		got = append(got, m.State+" "+m.Key)
		if m.At.IsZero() || m.Title == "" || m.Level == "" || (m.State == msgOpen) != (m.End == nil) && m.State != msgIgnored && m.State != msgOff {
			b.t.Errorf("incomplete: %+v", m)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		b.t.Fatalf("the list is %q, want %q", got, want)
	}
	return list
}

// restart forgets what is kept in memory only.
func (b *box) restart() {
	b.t.Helper()
	if err := os.RemoveAll(runDir); err != nil {
		b.t.Fatal(err)
	}
}

func sick(b *box) { b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: sdaBad, code: 8} }
func well(b *box) { b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{out: sdaGood} }

func TestMessagesShowWhatWasToldAndHowItStands(t *testing.T) {
	b := diskBox(t)
	b.round()
	b.stands()
	if _, err := os.Stat(historyPath()); err == nil {
		t.Fatal("written though nothing was told")
	}
	sick(b)
	b.expect(b.round(), "needs attention")
	m := b.stands("open disk:S1")[0]
	if m.Level != levelError || !strings.Contains(m.Text, "health test") || !strings.Contains(m.Title, "Acme 4TB S1") {
		t.Errorf("%+v", m)
	}
	before, err := os.Stat(historyPath())
	if err != nil {
		t.Fatal(err)
	}
	b.round()
	b.restart()
	b.round()
	if after, err := os.Stat(historyPath()); err != nil || !os.SameFile(before, after) {
		t.Error("written again though nothing changed", err)
	}
	well(b)
	b.expect(b.round(), "Well again")
	m = b.stands("solved disk:S1")[0]
	if m.End.Before(m.At) {
		t.Errorf("%+v", m)
	}
	b.restart()
	b.stands("solved disk:S1")
}

func TestMessagesNotSentAreNotListed(t *testing.T) {
	b := diskBox(t)
	b.refuse = true
	sick(b)
	b.round()
	b.stands()
	b.refuse = false
	b.round()
	b.stands("open disk:S1")
	b.refuse = true
	well(b)
	b.round()
	b.stands("open disk:S1") // the message that it is well has not left yet
}

func TestMessagesAboutTheCheckItself(t *testing.T) {
	b := diskBox(t)
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{err: errors.New("smartctl gave no answer")}
	b.round()
	b.round()
	b.expect(b.round(), "Disk health could not be checked")
	b.stands("open check:disk")
	well(b)
	b.expect(b.round(), "normal|Works again: Disk health|It could not be checked from ")
	b.stands("solved check:disk")
}

// A check that is switched off is not one that works again.
func TestMessagesOfASwitchedOffCheck(t *testing.T) {
	b := diskBox(t)
	b.cmd["smartctl -n standby -j -H -A /dev/sda"] = answerOf{err: errors.New("smartctl gave no answer")}
	b.cmd["smartctl -n standby -j -H -A /dev/nvme0n1"] = answerOf{out: `{"smart_status":{"passed":true},"nvme_smart_health_information_log":{"critical_warning":8,"media_errors":0}}`}
	b.round()
	b.round()
	b.round()
	b.settings(func(s *Settings) { s.Disks = false })
	b.expect(b.round())
	b.stands("off check:disk", "off disk:N1")
}

func TestMessagesIgnored(t *testing.T) {
	b := diskBox(t)
	sick(b)
	b.round()
	b.settings(func(s *Settings) { s.Ignore = []string{"disk:S1"} })
	b.stands("ignored disk:S1") // at once, before any check
	b.round()
	b.settings(func(s *Settings) { s.Ignore = nil })
	b.stands("ignored disk:S1") // the check wrote it down
	b.round()
	b.stands("open disk:S1", "ignored disk:S1")
}

func TestMessageToldAgain(t *testing.T) {
	b := zfsBox(t)
	b.cmd["zpool status"] = answerOf{out: zstatus("tank", "ONLINE", "0     0     7", "No known data errors")}
	b.round()
	b.cmd["zpool list"] = answerOf{out: "tank\tDEGRADED\t40\n"}
	b.round()
	b.stands("open zfs:tank", "updated zfs:tank")
}

// State files of 2026.1230.1 and .2 hold what was told and no list of messages.
func TestMessagesAfterAnUpdate(t *testing.T) {
	b := diskBox(t)
	b.write(filepath.Join(pluginDir, "state.json"), `{"items":{
		"disk:S1":{"key":"disk:S1","title":"Disk Acme 4TB S1 needs attention","level":"error","rank":1000,"told":true,"told_rank":1000,"since":"2026-12-29T10:00:00Z"},
		"oldrule:x":{"key":"oldrule:x","title":"A rule of an earlier version","level":"warning","rank":1,"told":true,"told_rank":1,"since":"2026-12-28T10:00:00Z"},
		"check:oldcheck":{"key":"check:oldcheck","title":"Old check could not be checked","level":"warning","rank":0,"told":true,"told_rank":0,"since":"2026-12-27T10:00:00Z"}},"zfs":null}`)
	sick(b)
	if b.round(); len(b.sent) != 2 || b.about("No longer checked: Old check") != 1 || b.about("No longer checked: A rule of an earlier version") != 1 {
		t.Fatalf("%q", b.sent)
	}
	list := b.stands("open disk:S1", "replaced oldrule:x", "replaced check:oldcheck")
	if !list[0].At.Equal(time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("%+v", list[0])
	}
	b.expect(b.round()) // said once
}

func TestMessagesDamaged(t *testing.T) {
	b := diskBox(t)
	b.write(historyPath(), `{"messages":[`)
	if _, warnings, _ := b.list(); len(warnings) != 1 || !strings.Contains(warnings[0], "messages.json cannot be read") {
		t.Errorf("%q", warnings)
	}
	sick(b)
	b.expect(b.round(), "needs attention")
	b.stands("open disk:S1")
	_, warnings, note := b.list()
	if len(warnings) != 0 || !strings.Contains(note, "put aside as "+historyPath()+".damaged") {
		t.Errorf("%q %q", warnings, note)
	}
	if was, err := os.ReadFile(historyPath() + ".damaged"); err != nil || string(was) != `{"messages":[` {
		t.Errorf("%q %v", was, err)
	}
}

// A list that cannot be read is left as it is, and checks go on.
func TestMessagesUnreadable(t *testing.T) {
	b := diskBox(t)
	if err := os.MkdirAll(filepath.Join(historyPath(), "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	sick(b)
	b.expect(b.round(), "needs attention")
	b.expect(b.round())
	if _, err := os.Stat(filepath.Join(historyPath(), "x")); err != nil {
		t.Error(err)
	}
}

func TestMessagesAreBounded(t *testing.T) {
	var h history
	at := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	h.add(Message{Key: "old:open", At: at})
	for i := range 300 {
		h.add(Message{Key: fmt.Sprintf("k:%d", i), At: at})
		h.close(fmt.Sprintf("k:%d", i), msgSolved, at)
	}
	h.trim()
	if len(h.Messages) != historyMost || h.Messages[0].Key != "old:open" || h.Messages[historyMost-1].Key != "k:299" || h.Messages[1].Key != "k:101" {
		t.Errorf("%d, first %s %s, last %s", len(h.Messages), h.Messages[0].Key, h.Messages[1].Key, h.Messages[len(h.Messages)-1].Key)
	}
}

func TestMessageOfStoppedChecks(t *testing.T) {
	b := diskBox(t)
	now := time.Now()
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := watch(now.Add(-time.Hour), now); err != nil {
		t.Fatal(err)
	}
	b.stands("open " + stalledKey)
	b.expect(b.round(), "Checks run again.")
	b.stands("solved " + stalledKey)
}

// The guard tells once; a list that cannot be written then gets the message later.
func TestMessageOfStoppedChecksIsListedLater(t *testing.T) {
	b := diskBox(t)
	now := time.Now()
	if err := errors.Join(os.MkdirAll(runDir, 0o700), os.MkdirAll(historyPath(), 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := watch(now.Add(-time.Hour), now); err == nil {
		t.Fatal("control: the list was written")
	}
	sent := len(b.sent)
	if err := os.Remove(historyPath()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := watch(now.Add(-time.Hour), now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	b.stands("open " + stalledKey)
	if len(b.sent) != sent || sent != 1 {
		t.Fatalf("%q", b.sent)
	}
}

func TestMessageFitsMOS(t *testing.T) {
	for _, text := range []string{strings.Repeat(`"`, 900), strings.Repeat(`\`, 900), strings.Repeat("ä", 900), "short"} {
		got, err := encode(text, text, "warning")
		var m struct{ Message string }
		if err == nil {
			err = json.Unmarshal(got, &m)
		}
		if err != nil || len(got) > 1024 || !strings.HasSuffix(m.Message, "State: Server Checkup page.") {
			t.Errorf("%d bytes, %v: %q", len(got), err, m.Message)
		}
	}
}

// Names are never cut in the middle: whole reasons, and how many are left out.
func TestReasonsAreCutBetweenThem(t *testing.T) {
	var why []string
	for _, n := range []string{"import", "mover", "shares", "spindown", "files"} {
		why = append(why, "the record of the plugin holdfast-"+n+" (template.json) cannot be read")
	}
	got := brief(&partly{why: why}, 200)
	if got != why[0]+"; "+why[1]+"; and 3 more" {
		t.Errorf("%q", got)
	}
	if got := brief(&partly{why: why[:1]}, 200); got != why[0] {
		t.Errorf("%q", got)
	}
	if got := brief(errors.Join(errors.New("a: one"), errors.New("b: two")), 8); got != "a: one; and 1 more" {
		t.Errorf("%q", got)
	}
}
