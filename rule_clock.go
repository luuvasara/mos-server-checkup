// The clock is not set from a time server. Where ntpq can say why, the finding
// does: no server answers, too few answer, or those that do are not agreed on.
package main

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// synchronised asks the kernel (adjtimex(2)): state 5 is TIME_ERROR.
var synchronised = func() (bool, error) {
	var t syscall.Timex
	state, err := syscall.Adjtimex(&t)
	return state != 5, err
}

const ntpConf = "/etc/ntpsec/ntp.conf"

// After ntpd sets the clock its table says .STEP. until a server answers, which
// takes about a minute, and keeps saying it if none does. It does not say since
// when, so that is remembered from the first check that sees it.
const stepLimit = 10 * time.Minute

var steppedSince time.Time

func init() {
	register(Rule{
		ID: "clock", Level: levelWarning,
		Title: "The clock is not synchronised",
		Why:   "With a wrong clock certificates are refused, schedules run at the wrong time and logs cannot be compared.",
		Fix:   "Check the time server in MOS's system settings and that the server reaches it.",
		Link:  "/mosSettings/system",
		Find:  findClock,
		Tests: []Case{
			{Name: "not synchronised", Unsynced: true, Want: "not synchronised"},
			{Name: "synchronised"},
		},
	})
}

func findClock(ctx context.Context) ([]Found, error) {
	ok, err := synchronised()
	if ok {
		steppedSince = time.Time{}
	}
	if err != nil || ok {
		return nil, err
	}
	bare := Found{What: "The system says its clock is not synchronised with a time server."}
	// without a table from ntpq the finding stands, only without the reason
	out, err := output(ctx, "ntpq", "-pn")
	if err != nil {
		return []Found{bare}, nil
	}
	peers, table := timeServers(out)
	if !table {
		return []Found{bare}, nil
	}
	return []Found{explain(peers, serversNeeded(), justSet(peers))}, nil
}

// peer is one time server in "ntpq -pn": the mark before it, whether it answers
// with a time of its own, and how far that is from this clock, in milliseconds.
type peer struct {
	mark    byte
	answers bool
	stepped bool // ntpd has just set the clock by this one and starts over
	offset  float64
}

// timeServers reads the table; false if there is none. A line ends in refid, st,
// t, when, poll, reach, delay, offset and jitter. Pool names (refid .POOL.) are
// not servers. A long address is cut short, not wrapped.
func timeServers(out string) (peers []peer, table bool) {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "=") {
			table = true
			continue
		}
		if !table || line == "" {
			continue
		}
		f := strings.Fields(line[1:])
		if len(f) < 10 {
			continue
		}
		f = f[len(f)-9:]
		stratum, err1 := strconv.Atoi(f[1])
		offset, err2 := strconv.ParseFloat(f[7], 64)
		if f[0] == ".POOL." || err1 != nil || err2 != nil {
			continue
		}
		peers = append(peers, peer{line[0], f[5] != "0" && stratum < 16, f[0] == ".STEP.", offset})
	}
	return peers, table
}

// justSet says whether the servers are quiet because ntpd has only now set the
// clock and started over with them.
func justSet(peers []peer) bool {
	stepped := false
	for _, p := range peers {
		if p.answers {
			steppedSince = time.Time{}
			return false
		}
		stepped = stepped || p.stepped
	}
	if !stepped {
		steppedSince = time.Time{}
		return false
	}
	if steppedSince.IsZero() {
		steppedSince = clockNow()
	}
	return clockNow().Sub(steppedSince) < stepLimit
}

// serversNeeded is how many agreeing servers ntpd asks for before it sets the
// clock: "tos minsane N", 1 where nothing says otherwise.
func serversNeeded() int {
	need := 1
	b, err := read(ntpConf)
	if err != nil {
		return need
	}
	for _, line := range strings.Split(string(b), "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "tos" {
			continue
		}
		for i := 1; i+1 < len(f); i += 2 {
			if n, err := strconv.Atoi(f[i+1]); err == nil && f[i] == "minsane" && n > 0 {
				need = n
			}
		}
	}
	return need
}

// explain says which case it is and what helps.
func explain(peers []peer, need int, justSet bool) Found {
	var offsets []string
	chosen, falseticker := false, false
	for _, p := range peers {
		if !p.answers {
			continue
		}
		offsets = append(offsets, milliseconds(p.offset))
		chosen = chosen || p.mark == '*' || p.mark == 'o'
		// ntpq's mark for a server discarded by the intersection algorithm
		falseticker = falseticker || p.mark == 'x'
	}
	n := len(offsets)
	answer := fmt.Sprintf("%d time servers answer", n)
	if n == 1 {
		answer = "1 time server answers"
	}
	by := strings.Join(offsets[:min(n, 4)], ", ")
	switch {
	case n == 0 && justSet:
		return Found{What: "The clock is not synchronised yet: the time service has just set it and is asking the servers again.",
			Do: "This passes by itself within minutes. If it does not, the next checks say that no server answers."}
	case n == 0:
		return Found{What: "The clock is not synchronised: no time server answers.",
			Do: "Check the time server names in System settings, and that this server reaches them (NTP, UDP port 123)."}
	case chosen:
		return Found{What: "The clock is not synchronised yet: the time service has chosen a server. Off by " + by + ".",
			Do: "This passes by itself, usually within minutes. If it stays, look at the system log for ntpd."}
	case n < need:
		return Found{
			What: fmt.Sprintf("The clock is not synchronised: %s, and the time service here sets the clock only when %d agree (minsane in %s). Off by %s.", answer, need, ntpConf, by),
			Do:   fmt.Sprintf("Add time servers in System settings until %d different ones answer, ex. those of your national time service. Two names can lead to the same machine, which counts once.", need),
		}
	}
	if falseticker {
		return Found{What: fmt.Sprintf("The clock is not synchronised: %s, but the servers disagree. Off by %s.", answer, by),
			Do: "Use other time servers in System settings, ex. those of your national time service, at least three so that a wrong one is outvoted."}
	}
	return Found{What: fmt.Sprintf("The clock is not synchronised: %s, but none has been chosen. Off by %s.", answer, by),
		Do: "Shortly after a start this passes by itself. If it stays, look at the system log for ntpd and at the server lines in " + ntpConf + ": a server marked noselect, or one too far away, is not used."}
}

func milliseconds(ms float64) string {
	if math.Abs(ms) >= 1000 {
		return fmt.Sprintf("%+.1f s", ms/1000)
	}
	return fmt.Sprintf("%+.0f ms", ms)
}
