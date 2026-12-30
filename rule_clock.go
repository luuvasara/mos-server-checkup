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

// Nothing is said for this long after a start. ntpd first sets the clock, asks the
// servers again and measures for about 15 minutes before the kernel calls it synchronised.
const clockSettles = 30 * time.Minute

// Nothing is said either while a server is chosen and the clock is nearer to it than
// this: none of what a wrong clock does happens then. In milliseconds.
const clockNear = 1000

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
	if err != nil || ok {
		return nil, err
	}
	if uptime() < clockSettles {
		return nil, errTooEarly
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
	for _, p := range peers {
		if p.chosen() && math.Abs(p.offset) < clockNear {
			return nil, nil
		}
	}
	return []Found{explain(peers, serversNeeded())}, nil
}

// peer is one time server in "ntpq -pn": the mark before it, whether it answers
// with a time of its own, and how far that is from this clock, in milliseconds.
type peer struct {
	mark    byte
	answers bool
	stepped bool // ntpd has just set the clock by this one and starts over
	offset  float64
}

// chosen: ntpd goes by this server (ntpq's marks * and o).
func (p peer) chosen() bool { return p.answers && (p.mark == '*' || p.mark == 'o') }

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
func explain(peers []peer, need int) Found {
	var offsets []string
	chosen, falseticker, stepped := false, false, false
	for _, p := range peers {
		if !p.answers {
			stepped = stepped || p.stepped
			continue
		}
		offsets = append(offsets, milliseconds(p.offset))
		chosen = chosen || p.chosen()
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
	case n == 0 && stepped:
		return Found{What: "The clock is not synchronised: no time server has answered since the time service last set the clock.",
			Do: "Check the time server names in System settings, and that this server reaches them (NTP, UDP port 123)."}
	case n == 0:
		return Found{What: "The clock is not synchronised: no time server answers.",
			Do: "Check the time server names in System settings, and that this server reaches them (NTP, UDP port 123)."}
	case chosen:
		return Found{What: "The clock is not synchronised: the time service has chosen a server and is still correcting the clock. Off by " + by + ".",
			Do: "A small difference passes by itself. If it stays, look at the system log for ntpd."}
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
