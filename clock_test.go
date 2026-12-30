package main

// "ntpq -pn" of NTPsec (Debian trixie) against made-up time servers in containers,
// addresses replaced: a server 227 ms ahead, one 5 s ahead and one 7 s behind.

import (
	"strings"
	"testing"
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
		{"disagree", ntpqDisagree, conf, []string{"3 time servers answer", "not found them agreeing", "+227 ms, +5.0 s, -7.0 s"}, []string{"disagree"}},
		{"one is enough here", ntpqTooFew, nil, []string{"1 time server answers, but the time service has not found them agreeing"}, nil},
		{"chosen", chosen, conf, []string{"has chosen a server", "+227 ms"}, []string{"by itself"}},
		{"just set", ntpqStepped, conf, []string{"has just set it"}, []string{"by itself"}},
		{"no daemon", ntpqNoDaemon, conf, []string{"not synchronised with a time server"}, nil},
	} {
		got, err := runCase(t, clock, Case{Name: c.name, Unsynced: true, Files: c.conf, Commands: map[string]string{"ntpq -pn": c.out}})
		if err != nil || len(got) != 1 {
			t.Errorf("%s: %v %v", c.name, got, err)
			continue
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
