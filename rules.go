// Rules find settings that will cause trouble later. Each rule is one file,
// rule_<id>.go, with what it says, its source and its own test inputs. A rule
// reads and says; it changes nothing.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Levels. Errors and warnings are sent as notifications, advice stays on the page.
const (
	levelError   = "error"
	levelWarning = "warning"
	levelAdvice  = "advice"
)

// Rule is the form every rule has.
type Rule struct {
	ID     string // also the file name: rule_<ID>.go
	Level  string
	Title  string
	Why    string
	Fix    string
	Link   string // the MOS page or plugin that fixes it
	Source string // where the advice comes from; needed for advice
	// Find reports what it sees now; nothing means all is in order, and an
	// error means that it could not look.
	Find  func(context.Context) ([]Found, error)
	Tests []Case
}

// Found is one finding of a rule.
type Found struct {
	ID    string // tells findings of one rule apart; may be empty
	What  string
	Level string // if not the rule's own
	Title string // if not the rule's own
	// The rest too, if not the rule's own; Rank is told again when it grows.
	Why, Do, Source string
	Rank            int
	Sources         []Ref // more than one source, each with its name
	Link            string
	Announce        bool // advice that is told once
	Confirm         int  // checks in a row before it is shown, if not the level's own
}

// Case is a test input of a rule: files and program answers of a made-up server.
type Case struct {
	Name     string
	Files    map[string]string // path: content
	Commands map[string]string // command line: output
	Unsynced bool              // the clock is not synchronised
	Want     string            // part of What; empty: nothing is found
}

var rules []Rule

func register(r Rule) { rules = append(rules, r) }

// sysRoot is put before the paths rules read; tests point it at a made-up server.
var sysRoot = ""

var clockNow = time.Now

func onServer(path string) string { return filepath.Join("/", sysRoot, path) }

func read(path string) ([]byte, error) { return os.ReadFile(onServer(path)) }

// output is a program's answer; a program that fails is an error.
func output(ctx context.Context, name string, args ...string) (string, error) {
	out, code, err := run(ctx, name, args...)
	if err == nil && code != 0 {
		err = fmt.Errorf("%s failed with status %d", name, code)
	}
	return string(out), err
}

// guests are the virtual machines defined; none if libvirt is not running.
func guests(ctx context.Context) ([]string, error) {
	on, err := running("libvirtd")
	if err != nil || !on {
		return nil, err
	}
	out, err := output(ctx, "virsh", "list", "--all", "--name")
	if missing(err) {
		return nil, nil
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	return names, err
}

// errTooEarly: a rule cannot judge yet. Nothing new is reported, and what was told stays open.
var errTooEarly = errors.New("too early to tell")

// absent is not a failure: it says how each thing stands that has no finding now,
// ex. a virtual machine that is off cannot be judged. One it does not name is gone.
type absent map[string]Outcome

func (absent) Error() string { return "not all of them can be judged now" }

func (r Rule) check() aCheck {
	return aCheck{r.ID, r.Title, true, func(ctx context.Context) (Result, error) {
		found, err := r.Find(ctx)
		result := Result{Absent: func(string) Outcome { return Well }}
		var part *partly
		var stands absent
		switch {
		case errors.As(err, &stands):
			result.Absent, err = func(key string) Outcome {
				if o, ok := stands[key]; ok {
					return o
				}
				return Gone
			}, nil
		case errors.Is(err, errTooEarly):
			result.Absent, err = func(string) Outcome { return Unknown }, nil
		case errors.As(err, &part):
			result.Unsure = part.unsure
			result.Absent = func(key string) Outcome {
				if part.unsure[key] {
					return Unknown
				}
				return Well
			}
		case err != nil:
			result.Absent = func(string) Outcome { return Unknown }
		}
		for _, f := range found {
			i := Item{Key: r.ID + ":" + clean(f.ID), Title: r.Title, Level: r.Level, Rank: 1,
				Happened: f.What, Why: r.Why, Do: r.Fix, Link: r.Link, Source: r.Source}
			if f.Level != "" {
				i.Level = f.Level
			}
			if f.Title != "" {
				i.Title = f.Title
			}
			if i.Level == levelWarning {
				i.Confirm = 2
			}
			if i.Level == levelError {
				i.Rank = 2
			}
			i.Confirm = cmp.Or(f.Confirm, i.Confirm)
			i.Why, i.Do, i.Link = cmp.Or(f.Why, i.Why), cmp.Or(f.Do, i.Do), cmp.Or(f.Link, i.Link)
			i.Source, i.Rank, i.Announce = cmp.Or(f.Source, i.Source), cmp.Or(f.Rank, i.Rank), f.Announce
			if i.Sources = f.Sources; len(i.Sources) > 0 {
				i.Source = ""
			}
			result.Items = append(result.Items, i)
		}
		return result, err
	}}
}

func ruleChecks() []aCheck {
	sorted := slices.Clone(rules)
	slices.SortFunc(sorted, func(a, b Rule) int { return strings.Compare(a.ID, b.ID) })
	var out []aCheck
	for _, r := range sorted {
		out = append(out, r.check())
	}
	return out
}
