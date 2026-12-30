// What is wrong, what was told about it, and when to say something.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Item is one thing that is wrong.
type Item struct {
	Key      string    `json:"key"` // check:identity, ex. disk:SERIAL
	Title    string    `json:"title"`
	Happened string    `json:"happened"`
	Why      string    `json:"why"`
	Do       string    `json:"do"`
	Level    string    `json:"level"` // error, warning or advice
	Link     string    `json:"link,omitempty"`
	Source   string    `json:"source,omitempty"`
	Rank     int       `json:"rank"`              // told again when it grows
	Confirm  int       `json:"-"`                 // checks in a row before it is told
	Pending  bool      `json:"pending,omitempty"` // shown, not told yet: it has not stayed long enough
	Since    time.Time `json:"since"`
	Told     bool      `json:"told"`
	ToldRank int       `json:"told_rank"`
	Announce bool      `json:"announce,omitempty"` // advice that is told once
	Sources  []Ref     `json:"sources,omitempty"`
}

// Ref is a source and the name of who gives it.
type Ref struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (i *Item) check() string { c, _, _ := strings.Cut(i.Key, ":"); return c }

// Outcome is what a check knows of a thing told earlier that it does not report now.
type Outcome int

const (
	Unknown Outcome = iota // not looked at: it stays as it was
	Well
	Gone    // no longer there, nothing to say
	Removed // no longer there, and that is said
)

// Result of one check.
type Result struct {
	Items  []Item
	Absent func(key string) Outcome
	Unsure map[string]bool // keys of which only a part could be looked at
}

// State lives in memory; what was told is also kept on the flash drive.
type State struct {
	Checked time.Time         `json:"checked"`
	Items   map[string]*Item  `json:"items"`
	Count   map[string]int    `json:"count"` // checks in a row an item was seen
	ZFS     []string          `json:"zfs"`   // ZFS pools seen
	Jobs    Jobs              `json:"jobs"`
	Ignored map[string]string `json:"ignored"` // found now and ignored: key to title
	Errors  []string          `json:"errors"`
}

type kept struct {
	Items map[string]*Item `json:"items"`
	ZFS   []string         `json:"zfs"`
}

func newState() *State { return &State{Items: map[string]*Item{}, Count: map[string]int{}} }

// readState takes the state in memory, or after a restart what the flash drive holds.
func readState() (*State, error) {
	s := newState()
	b, err := os.ReadFile(filepath.Join(runDir, "state.json"))
	if errors.Is(err, fs.ErrNotExist) {
		var k kept
		b, err = os.ReadFile(filepath.Join(pluginDir, "state.json"))
		if errors.Is(err, fs.ErrNotExist) {
			return s, nil
		}
		if err == nil {
			err = json.Unmarshal(b, &k)
		}
		if err == nil {
			s.ZFS = k.ZFS
			if k.Items != nil {
				s.Items = k.Items
			}
		}
	} else if err == nil {
		err = json.Unmarshal(b, s)
	}
	if err != nil {
		if !damaged(err) {
			return newState(), fmt.Errorf("what was told earlier cannot be read, so nothing is checked until it can: %w", err)
		}
		return newState(), fmt.Errorf("what was told earlier is damaged, so it may be told again: %w", err)
	}
	if s.Items == nil {
		s.Items = map[string]*Item{}
	}
	if s.Count == nil {
		s.Count = map[string]int{}
	}
	for k, v := range s.Items {
		if v == nil {
			delete(s.Items, k)
		}
	}
	return s, nil
}

// damaged says that a file was read and its content cannot be used: whatever failed
// was not the reading. Decoding fails in more ways than bad syntax, ex. a date that is none.
func damaged(err error) bool {
	var reading *fs.PathError
	return err != nil && !errors.As(err, &reading)
}

// write saves the state; the flash drive is written only when what it holds changes.
func (s *State) write() error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := replaceFile(filepath.Join(runDir, "state.json"), b, 0o600); err != nil {
		return err
	}
	k := kept{Items: map[string]*Item{}, ZFS: s.ZFS}
	for key, i := range s.Items {
		if i.Told {
			// Only what decides about telling: counts in the text change often.
			k.Items[key] = &Item{Key: key, Title: i.Title, Level: i.Level, Rank: i.ToldRank, Told: true, ToldRank: i.ToldRank, Since: i.Since,
				Sources: i.Sources} // which list said it: a switched-off list goes without a word
		}
	}
	b, err = json.Marshal(k)
	if err != nil {
		return err
	}
	path := filepath.Join(pluginDir, "state.json")
	old, err := os.ReadFile(path)
	if err == nil && bytes.Equal(old, b) || errors.Is(err, fs.ErrNotExist) && len(k.Items) == 0 && len(k.ZFS) == 0 {
		return nil
	}
	return replaceFile(path, b, 0o600)
}

// priority is MOS's word for a level.
func priority(level string) string {
	switch level {
	case levelError:
		return "alert"
	case levelAdvice:
		return "normal"
	}
	return "warning"
}

// perCheck is the most messages one check sends; the rest follow at the next.
const perCheck = 8

// apply compares what the checks found with what was told, and sends what changed.
func (s *State) apply(set Settings, results map[string]Result, now time.Time) error {
	var failed []error
	sent := 0
	send := func(title, message, priority string) bool {
		if sent >= perCheck {
			return false
		}
		if err := notify(title, message, priority); err != nil {
			failed = append(failed, err)
			return false
		}
		sent++
		return true
	}
	found := map[string]Item{}
	for _, r := range results {
		for _, i := range r.Items {
			found[i.Key] = i
		}
	}
	for key := range s.Count {
		if _, ok := found[key]; !ok {
			delete(s.Count, key)
		}
	}
	keys := make([]string, 0, len(found))
	for k := range found {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	s.Ignored = map[string]string{}
	for _, key := range keys {
		if slices.Contains(set.Ignore, key) {
			s.Ignored[key] = found[key].Title
			delete(s.Items, key)
			continue
		}
		i := found[key]
		// Part of what was known cannot be read now: milder words do not replace it.
		if old := s.Items[key]; old != nil && results[i.check()].Unsure[key] && old.Rank > i.Rank {
			worse := *old
			if worse.Happened == "" { // kept over a restart without its text
				worse.Happened, worse.Why, worse.Do, worse.Link, worse.Source = i.Happened, i.Why, i.Do, i.Link, i.Source
			}
			i = worse
		}
		s.Count[key] = min(s.Count[key]+1, 1000)
		old := s.Items[key]
		// A failed check is on the page at once, so that it never looks all well; it is told once it stays.
		i.Pending = i.check() == "check" && s.Count[key] < i.Confirm
		if old != nil {
			i.Since, i.Told, i.ToldRank = old.Since, old.Told, old.ToldRank
		} else if s.Count[key] < i.Confirm && !i.Pending {
			continue
		} else {
			i.Since = now
		}
		if !i.Pending && (i.Level != levelAdvice || i.Announce) && (!i.Told || i.Rank > i.ToldRank) {
			if send(i.Title, i.Happened+" "+i.Why+" "+i.Do, priority(i.Level)) {
				i.Told, i.ToldRank = true, i.Rank
			}
		}
		s.Items[key] = &i
	}
	for key, i := range s.Items {
		if _, ok := found[key]; ok {
			continue
		}
		r, ran := results[i.check()]
		if !ran || slices.Contains(set.Ignore, key) {
			delete(s.Items, key) // the check is off, or this is ignored now
			continue
		}
		outcome := Unknown
		if r.Absent != nil {
			outcome = r.Absent(key)
		}
		switch {
		case outcome == Unknown:
		case outcome == Gone || !i.Told:
			delete(s.Items, key)
		case outcome == Removed:
			if send("No longer there: "+i.Title, "It was reported as a problem and is not connected or listed any more.", "warning") {
				delete(s.Items, key)
			}
		default:
			if send("Well again: "+i.Title, "The problem reported "+i.Since.Format("2 Jan 15:04")+" is not seen any more.", "normal") {
				delete(s.Items, key)
			}
		}
	}
	return errors.Join(failed...)
}

// pages are MOS's pages where a problem of a check is put right.
var pages = map[string]string{"disk": "/disks", "zfs": "/pools", "fill": "/pools", "btrfs": "/pools", "mount": "/pools",
	"container": "/docker", "job": "/mosSettings/cron", "ups": "/mosSettings/nut", "space": "/dashboard"}

// check runs one round.
func check(ctx context.Context, out io.Writer, report bool) error {
	set, settingsErr := readSettings()
	if !set.Enabled {
		if report {
			return show(out, map[string]string{"skipped": "Checking is switched off. Switch it on and save."})
		}
		return nil
	}
	release, ok, err := lock("check.lock", report)
	if err != nil {
		return err
	}
	if !ok {
		return settingsErr // another check is running
	}
	defer release()
	if st, err := os.Lstat(ownLog); err == nil && st.Mode().IsRegular() && st.Size() > 1<<20 {
		if err := os.Truncate(ownLog, 0); err != nil {
			return err
		}
	}
	s, stateErr := readState()
	if stateErr != nil && !damaged(stateErr) {
		// Writing now would put an empty record over the one that could not be read.
		return errors.Join(settingsErr, stateErr)
	}
	dropOff(set, s.Items)
	now := time.Now()
	listErr := refreshLists(ctx, set, report, now)
	results := map[string]Result{}
	var errs []string
	trouble := Result{Absent: func(string) Outcome { return Well }}
	for _, c := range checks(set, s) {
		if !c.on {
			continue
		}
		r, err := c.run(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for i := range r.Items {
			if r.Items[i].Link == "" {
				r.Items[i].Link = pages[c.name]
			}
		}
		if err != nil {
			errs = append(errs, c.title+": "+err.Error())
			trouble.Items = append(trouble.Items, Item{Key: "check:" + c.name, Title: c.title + " could not be checked",
				Happened: clip(err.Error(), 200) + ".", Why: "Until this works, problems there are not noticed.",
				Do: "Open Server Checkup and press Check now; if it stays, look at " + ownLog + ".", Level: levelWarning, Confirm: 3})
			if r.Absent == nil {
				r.Absent = func(string) Outcome { return Unknown }
			}
		}
		results[c.name] = r
	}
	results["check"] = trouble
	sendErr := s.apply(set, results, now)
	s.Checked, s.Errors = now, errs
	writeErr := s.write()
	stalled := filepath.Join(runDir, "stalled")
	if _, err := os.Stat(stalled); err == nil {
		if notify("Server Checkup checks again", "Checks run again.", "normal") == nil {
			sendErr = errors.Join(sendErr, os.Remove(stalled))
		}
	}
	all := errors.Join(settingsErr, stateErr, sendErr, writeErr, listErr)
	// The guard watches that checks keep coming; a check watches the guard.
	if err := startGuard(); err != nil {
		all = errors.Join(all, err)
	}
	if report && all == nil {
		return show(out, map[string]bool{"checked": true})
	}
	return all
}

// status is what the page shows.
func status(out io.Writer) error {
	set, settingsErr := readSettings()
	s, stateErr := readState()
	dropOff(set, s.Items)
	items := []*Item{}
	for _, i := range s.Items {
		items = append(items, i)
	}
	slices.SortFunc(items, func(a, b *Item) int { return strings.Compare(a.Key, b.Key) })
	warnings := []string{}
	// Only what concerns the whole check: one that failed is a finding of its own.
	for _, e := range []error{settingsErr, stateErr} {
		if e != nil {
			warnings = append(warnings, e.Error())
		}
	}
	lists := viewLists(set)
	warnings = append(warnings, listWarnings(lists)...)
	answer := map[string]any{"lists": lists, "ignored": s.Ignored, "enabled": set.Enabled, "interval": set.Interval, "items": items, "warnings": warnings}
	if !s.Checked.IsZero() {
		answer["checked"] = s.Checked
	}
	return show(out, answer)
}
