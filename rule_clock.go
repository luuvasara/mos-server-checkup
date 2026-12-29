// The clock is not set from a time server.
package main

import (
	"context"
	"syscall"
)

// synchronised asks the kernel (adjtimex(2)): state 5 is TIME_ERROR.
var synchronised = func() (bool, error) {
	var t syscall.Timex
	state, err := syscall.Adjtimex(&t)
	return state != 5, err
}

func init() {
	register(Rule{
		ID: "clock", Level: levelWarning,
		Title: "The clock is not synchronised",
		Why:   "With a wrong clock certificates are refused, schedules run at the wrong time and logs cannot be compared.",
		Fix:   "Check the time server in MOS's system settings and that the server reaches it.",
		Link:  "/mosSettings/system",
		Find: func(_ context.Context) ([]Found, error) {
			ok, err := synchronised()
			if err != nil || ok {
				return nil, err
			}
			return []Found{{What: "The system says its clock is not synchronised with a time server."}}, nil
		},
		Tests: []Case{
			{Name: "not synchronised", Unsynced: true, Want: "not synchronised"},
			{Name: "synchronised"},
		},
	})
}
