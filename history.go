// The messages that were sent and how each stands now. MOS keeps its own list in
// memory unless told otherwise and marks nothing as solved, so this one is kept
// on the flash drive. It is written only when something changes.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// How a message stands.
const (
	msgOpen     = "open"
	msgSolved   = "solved"
	msgGone     = "gone"     // what it was about is not there any more
	msgIgnored  = "ignored"  // ignored on the page
	msgOff      = "off"      // its check or list is switched off
	msgReplaced = "replaced" // this version has no such check
	msgUpdated  = "updated"  // a later message about the same thing
	msgClosed   = "closed"   // what was told of it was lost
)

const (
	historyMost    = 200
	stalledKey     = "check:stalled" // told by the guard, ended by any check
	historyNoteFor = 7 * 24 * time.Hour
)

// Message is one thing that was told.
type Message struct {
	Key   string     `json:"key"`
	Title string     `json:"title"`
	Text  string     `json:"text,omitempty"`
	Level string     `json:"level"`
	At    time.Time  `json:"at"`
	State string     `json:"state"`
	End   *time.Time `json:"end,omitempty"`
}

type history struct {
	Messages []Message  `json:"messages"` // oldest first
	Note     string     `json:"note,omitempty"`
	Noted    *time.Time `json:"noted,omitempty"`
}

func historyPath() string { return filepath.Join(pluginDir, "messages.json") }

func (h *history) open(key string) int {
	for i := len(h.Messages) - 1; i >= 0; i-- {
		if h.Messages[i].Key == key && h.Messages[i].State == msgOpen {
			return i
		}
	}
	return -1
}

func (h *history) close(key, state string, now time.Time) {
	for i := h.open(key); i >= 0; i = h.open(key) {
		h.Messages[i].State, h.Messages[i].End = state, &now
	}
}

func (h *history) add(m Message) {
	h.close(m.Key, msgUpdated, m.At)
	m.State = msgOpen
	h.Messages = append(h.Messages, m)
}

// trim keeps the list short: the oldest that are over go first.
func (h *history) trim() {
	over := len(h.Messages) - historyMost
	h.Messages = slices.DeleteFunc(h.Messages, func(m Message) bool {
		if over <= 0 || m.State == msgOpen {
			return false
		}
		over--
		return true
	})
	if over > 0 {
		h.Messages = h.Messages[over:]
	}
}

// readHistory gives the list; a missing file is an empty one.
func readHistory() (history, []byte, error) {
	var h history
	b, err := os.ReadFile(historyPath())
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &h)
	}
	if err != nil {
		return history{}, b, fmt.Errorf("the list of messages %s cannot be read: %w", historyPath(), err)
	}
	return h, b, nil
}

// updateHistory changes the list. A damaged file is put aside and a new list
// begun; one that cannot be read is left alone.
func updateHistory(now time.Time, change func(*history)) error {
	release, _, err := lock("history.lock", true)
	if err != nil {
		return err
	}
	defer release()
	h, old, err := readHistory()
	var aside error
	if err != nil {
		if !damaged(err) {
			return err
		}
		to := historyPath() + ".damaged"
		if err := os.Rename(historyPath(), to); err != nil {
			return fmt.Errorf("the damaged list of messages cannot be put aside: %w", err)
		}
		h.Note, h.Noted = "The list of messages was damaged and was put aside as "+to+" on "+now.Format("2 Jan 15:04")+". This one was begun anew.", &now
		aside, old = errors.New(h.Note), nil
	}
	change(&h)
	h.trim()
	if old == nil && len(h.Messages) == 0 && h.Note == "" {
		return aside
	}
	b, err := json.Marshal(h)
	if err != nil {
		return errors.Join(aside, err)
	}
	if bytes.Equal(old, b) {
		return aside
	}
	return errors.Join(aside, replaceFile(historyPath(), b, 0o600))
}

// event is what one check did with a problem that was told.
type event struct {
	message Message // of a message just sent: state ""
	state   string  // otherwise: how the open one of message.Key ends
}

// record writes what a check told and ended. before are the problems told before
// it: one that has no message yet, ex. from an earlier version, gets one.
func record(before []Message, events []event, items map[string]*Item, now time.Time) error {
	return updateHistory(now, func(h *history) {
		for _, m := range before {
			if h.open(m.Key) < 0 {
				h.add(m)
			}
		}
		for _, e := range events {
			if e.state == "" {
				h.add(e.message)
			} else {
				h.close(e.message.Key, e.state, now)
			}
		}
		h.close(stalledKey, msgSolved, now) // a check runs
		for _, m := range h.Messages {
			if m.State == msgOpen && items[m.Key] == nil {
				h.close(m.Key, msgClosed, now)
			}
		}
	})
}

// shownMessages is the list for the page, newest first.
func shownMessages(set Settings, now time.Time) (list []Message, note string, err error) {
	h, _, err := readHistory()
	list = append([]Message{}, h.Messages...)
	slices.Reverse(list)
	slices.SortStableFunc(list, func(a, b Message) int { return b.At.Compare(a.At) })
	// A choice made since the last check counts at once.
	for i := range list {
		switch {
		case list[i].State != msgOpen:
		case slices.Contains(set.Ignore, list[i].Key):
			list[i].State = msgIgnored
		case !set.Enabled:
			list[i].State = msgOff
		}
	}
	if h.Noted != nil && now.Sub(*h.Noted) < historyNoteFor {
		note = h.Note
	}
	return list, note, err
}

// brief cuts a list of reasons between two of them, and says how many are left out.
func brief(err error, most int) string {
	why := strings.Split(err.Error(), "\n")
	var part *partly
	if errors.As(err, &part) {
		why = part.why
	}
	text, n := clip(why[0], most), 1
	for n < len(why) && len(text)+2+len(why[n]) <= most {
		text, n = text+"; "+why[n], n+1
	}
	if left := len(why) - n; left > 0 {
		text = fmt.Sprintf("%s; and %d more", text, left)
	}
	return text
}
