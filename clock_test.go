package main

// "ntpq -pn" of NTPsec (Debian trixie) against made-up time servers in containers,
// addresses replaced: a server 227 ms ahead, one 5 s ahead and one 7 s behind.

import (
	"strings"
	"testing"
	"time"
)

const (
	ntpqNoAnswer = `     remote           refid      st t when poll reach   delay   offset   jitter
===============================================================================
 192.0.2.9       .INIT.          16 u    -   64    0   0.0000   0.0000   0.0001
`
	ntpqTooFew = `     remote           refid      st t when poll reach   delay   offset   jitter
===============================================================================
+192.0.2.1       127.127.1.0      2 u   29   64    1   0.1149 227.0295   0.1153
 192.0.2.9       .INIT.          16 u    -   64    0   0.0000   0.0000   0.0001
`
	ntpqDisagree = `     remote           refid      st t when poll reach   delay   offset   jitter
===============================================================================
x192.0.2.1       127.127.1.0      2 u   29   64    1   0.0822 227.0196   0.0126
x192.0.2.2       127.127.1.0      2 u   28   64    1   0.1243 5000.041   0.0138
x192.0.2.3       127.127.1.0      2 u   27   64    1   0.1426 -6999.96   0.0180
`
	ntpqCut = `     remote           refid      st t when poll reach   delay   offset   jitter
===============================================================================
+2001:db8:77:123 127.127.1.0      2 u   29   64    1   0.1235 227.0209   0.0274
`
	ntpqStepped = `     remote           refid      st t when poll reach   delay   offset   jitter
===============================================================================
 192.0.2.1       .STEP.          16 u    -   64    0   0.0000   0.0000   0.0001
 192.0.2.2       .STEP.          16 u    -   64    0   0.0000   0.0000   0.0001
 192.0.2.3       .STEP.          16 u    -   64    0   0.0000   0.0000   0.0001
`
	ntpqNoDaemon = `***Socket error; probably ntpd is not running

rc=0
`
)

func TestClockSaysWhy(t *testing.T) {
	var clock Rule
	for _, r := range rules {
		if r.ID == "clock" {
			clock = r
		}
	}
	// Debian's and MOS's line: three servers that agree
	conf := map[string]string{"etc/ntpsec/ntp.conf": "driftfile /var/lib/ntpsec/ntp.drift\ntos maxclock 11\ntos minclock 4 minsane 3\npool 0.pool.example iburst\n"}
	chosen := strings.Replace(ntpqTooFew, "+192", "*192", 1)
	for _, c := range []struct {
		name, out string
		conf      map[string]string
		what, do  []string
	}{
		{"no answer", ntpqNoAnswer, conf, []string{"no time server answers"}, []string{"UDP port 123"}},
		{"too few", ntpqTooFew, conf, []string{"1 time server answers", "only when 3 agree", "Off by +227 ms"}, []string{"until 3 different ones answer"}},
		{"an address cut short", ntpqCut, conf, []string{"1 time server answers", "Off by +227 ms"}, nil},
		{"disagree", ntpqDisagree, conf, []string{"3 time servers answer", "the servers disagree", "+227 ms, +5.0 s, -7.0 s"}, []string{"at least three"}},
		{"one is enough here", ntpqTooFew, nil, []string{"1 time server answers, but none has been chosen", "+227 ms"}, []string{"system log", "noselect"}},
		{"chosen", chosen, conf, []string{"has chosen a server", "+227 ms"}, []string{"by itself"}},
		{"just set", ntpqStepped, conf, []string{"has just set it"}, []string{"by itself"}},
		{"no daemon", ntpqNoDaemon, conf, []string{"not synchronised with a time server"}, nil},
	} {
		got, err := runCase(t, clock, Case{Name: c.name, Unsynced: true, Files: c.conf, Commands: map[string]string{"ntpq -pn": c.out}})
		if err != nil || len(got) != 1 {
			t.Errorf("%s: %v %v", c.name, got, err)
			continue
		}
		// only ntpq's mark for it says that servers disagree
		if c.name != "disagree" && strings.Contains(got[0].What+got[0].Do, "disagree") {
			t.Errorf("%s: says the servers disagree: %q %q", c.name, got[0].What, got[0].Do)
		}
		for _, want := range c.what {
			if !strings.Contains(got[0].What, want) {
				t.Errorf("%s: %q lacks %q", c.name, got[0].What, want)
			}
		}
		for _, want := range c.do {
			if !strings.Contains(got[0].Do, want) {
				t.Errorf("%s: advice %q lacks %q", c.name, got[0].Do, want)
			}
		}
	}
}

// ntpd keeps .STEP. when the servers stop answering after it has set the clock:
// the same table 1000 s later as 5 s later (containers, servers removed).
func TestClockStillSteppedIsNoAnswer(t *testing.T) {
	var clock Rule
	for _, r := range rules {
		if r.ID == "clock" {
			clock = r
		}
	}
	old, now := clockNow, time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	defer func() { clockNow, steppedSince = old, time.Time{} }()
	clockNow, steppedSince = func() time.Time { return now }, time.Time{}
	for _, c := range []struct {
		after    time.Duration
		synced   bool
		out, say string
	}{
		{0, false, ntpqStepped, "has just set it"},
		{5 * time.Minute, false, ntpqStepped, "has just set it"},
		{11 * time.Minute, false, ntpqStepped, "no time server answers"},
		{3 * time.Hour, false, ntpqStepped, "no time server answers"},
		{4 * time.Hour, true, "", ""},
		{5 * time.Hour, false, ntpqStepped, "has just set it"},
		{6 * time.Hour, false, ntpqTooFew, "1 time server answers"},
		{7 * time.Hour, false, ntpqStepped, "has just set it"},
	} {
		now = time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC).Add(c.after)
		got, err := runCase(t, clock, Case{Name: c.say, Unsynced: !c.synced, Commands: map[string]string{"ntpq -pn": c.out}})
		if err != nil {
			t.Fatal(err)
		}
		if c.synced {
			if len(got) != 0 {
				t.Errorf("after %v: %v", c.after, got)
			}
		} else if len(got) != 1 || !strings.Contains(got[0].What, c.say) {
			t.Errorf("after %v: %v lacks %q", c.after, got, c.say)
		}
	}
}
