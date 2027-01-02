// The lists of plugins known to be outdated, vulnerable or rogue: one in the
// MOS Hub's repository and one in ours, each with its own switch. Each is kept
// and judged on its own. Asking for a file is all that is sent; nothing about
// the server goes with it.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// noticeSource is one list: a fixed address, not a setting.
type noticeSource struct{ ID, Label, Keeper, Address string }

var noticeSources = []noticeSource{
	{"mos", "MOS Hub list", "the keeper of the MOS Hub's list, ich777/mos-templates",
		"https://raw.githubusercontent.com/ich777/mos-templates/master/plugin-notices.json"},
	{"luuvasara", "luuvasara list", "the maker of this plugin, luuvasara/mos-templates",
		"https://raw.githubusercontent.com/luuvasara/mos-templates/main/plugin-notices.json"},
}

// on says whether the list's switch is on.
func (s Settings) on(src noticeSource) bool {
	if src.ID == "mos" {
		return s.NoticesMOS
	}
	return s.NoticesOwn
}

func (s Settings) anyNotices() bool { return s.NoticesMOS || s.NoticesOwn }

const (
	listSchema = 1
	listLimit  = 256 << 10 // bytes
	listMost   = 1000      // entries
	listAgain  = 24 * time.Hour
	listRetry  = 6 * time.Hour
	listSoon   = 10 * time.Minute   // the first retry while no list has been read since the start
	listStale  = 7 * 24 * time.Hour // failing this long is told
)

// The states of an entry.
const (
	stateOutdated   = "outdated"
	stateVulnerable = "vulnerable"
	stateRogue      = "rogue"
)

// Entry is one thing known about one plugin. The plugin is named by the address
// of its repository: its name is no identity.
type Entry struct {
	ID         string     `json:"id"`
	Repository string     `json:"repository"`
	Affected   Affected   `json:"affected"`
	State      string     `json:"state"`
	Date       string     `json:"date"`
	Reason     string     `json:"reason"`
	Source     string     `json:"source"`
	Instead    string     `json:"instead"`
	Fixed      string     `json:"fixed,omitempty"`
	When       *Condition `json:"when,omitempty"`
}

// Affected are all versions, or those from one and up to one (both included).
type Affected struct {
	All  bool   `json:"all,omitempty"`
	From string `json:"from,omitempty"`
	Upto string `json:"upto,omitempty"`
}

// Condition is what else has to hold on the server for an entry to apply.
type Condition struct {
	DockerNetwork string `json:"docker_network"` // a Docker network of this kind exists: ipvlan or macvlan
}

type pluginList struct {
	Serial  int64
	Updated string
	Entries []Entry
	Refused []string // entries that cannot be understood, and why
}

var entryID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// parseList reads a list. A file that is not one is refused as a whole; an entry
// that cannot be understood is left out and named, so that it matches nothing.
func parseList(b []byte) (pluginList, error) {
	var l pluginList
	if len(b) > listLimit {
		return l, fmt.Errorf("the list is larger than %d KiB", listLimit>>10)
	}
	var head struct{ Schema int }
	if err := json.Unmarshal(b, &head); err != nil {
		return l, fmt.Errorf("the list is broken: %w", err)
	}
	if head.Schema != listSchema {
		return l, fmt.Errorf("the list has schema %d and this version reads %d; update Server Checkup", head.Schema, listSchema)
	}
	var file struct {
		Schema  int               `json:"schema"`
		Serial  int64             `json:"serial"`
		Updated string            `json:"updated"`
		Entries []json.RawMessage `json:"entries"`
	}
	if err := strict(b, &file); err != nil {
		return l, fmt.Errorf("the list is broken: %w", err)
	}
	if _, err := time.Parse(time.DateOnly, file.Updated); err != nil || file.Serial < 1 || file.Entries == nil {
		return l, errors.New("the list lacks its serial number, its date (ex. 2026-12-30) or its entries")
	}
	if len(file.Entries) > listMost {
		return l, fmt.Errorf("the list has more than %d entries", listMost)
	}
	l.Serial, l.Updated = file.Serial, file.Updated
	seen := map[string]bool{}
	for n, raw := range file.Entries {
		var e Entry
		err := strict(raw, &e)
		if err == nil {
			err = e.valid()
		}
		if err == nil && seen[e.ID] {
			err = errors.New("its id is used twice")
		}
		if err != nil {
			l.Refused = append(l.Refused, fmt.Sprintf("entry %d: %s", n+1, clip(plain(err.Error()), 100)))
			continue
		}
		seen[e.ID] = true
		l.Entries = append(l.Entries, e)
	}
	return l, nil
}

// strict refuses what it does not know: an unknown condition left out would
// make an entry apply to everybody.
func strict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("something follows it")
	}
	return nil
}

func (e Entry) valid() error {
	if !entryID.MatchString(e.ID) {
		return errors.New("it needs an id of small letters, digits and dashes")
	}
	if _, ok := repoKey(e.Repository); !ok || !strings.HasPrefix(e.Repository, "https://") {
		return errors.New("it needs the exact https address of one repository, without wildcards")
	}
	switch e.State {
	case stateOutdated, stateVulnerable, stateRogue:
	default:
		return errors.New("its state is not outdated, vulnerable or rogue")
	}
	a := e.Affected
	bounds := a.From != "" || a.Upto != ""
	if a.All == bounds {
		return errors.New("it must name all versions, or from and upto")
	}
	for _, v := range []string{a.From, a.Upto, e.Fixed} {
		if _, ok := version(v); v != "" && !ok {
			return errors.New("a version of it is not numbers with dots, ex. 2026.1230.1")
		}
	}
	if from, ok := version(a.From); ok {
		if upto, ok := version(a.Upto); ok && compare(from, upto) > 0 {
			return errors.New("its from version is later than its upto version")
		}
	}
	if _, err := time.Parse(time.DateOnly, e.Date); err != nil {
		return errors.New("it needs a date, ex. 2026-12-30")
	}
	if strings.TrimSpace(e.Reason) == "" || strings.TrimSpace(e.Instead) == "" || !strings.HasPrefix(e.Source, "https://") {
		return errors.New("it needs a reason, what to do instead and an https source")
	}
	if e.When != nil && e.When.DockerNetwork != "ipvlan" && e.When.DockerNetwork != "macvlan" {
		return errors.New("its condition is not known")
	}
	return nil
}

// repoKey is a repository address as it is compared: host and path, without
// capitals, .git or a slash at the end, as GitHub and Gitea treat them.
func repoKey(address string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(address, "*?#") {
		return "", false
	}
	path := strings.Trim(u.Path, "/")
	path = strings.Trim(strings.TrimSuffix(strings.ToLower(path), ".git"), "/")
	if strings.Count(path, "/") < 1 || strings.Contains(path, "//") {
		return "", false
	}
	host := strings.ToLower(u.Host)
	if u.Scheme == "https" {
		host = strings.TrimSuffix(host, ":443")
	} else {
		host = strings.TrimSuffix(host, ":80")
	}
	return host + "/" + path, true
}

// version is a version of numbers with dots, ex. 2026.1230.1 or v1.4.
func version(s string) ([]int, bool) {
	var out []int
	for _, part := range strings.Split(strings.TrimPrefix(s, "v"), ".") {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || strings.HasPrefix(part, "+") {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

func compare(a, b []int) int {
	for i := 0; i < max(len(a), len(b)); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// covers says whether a version is among the affected; known is false when
// that cannot be told from how the version is written.
func (a Affected) covers(installed string) (yes, known bool) {
	if a.All {
		return true, true
	}
	v, ok := version(installed)
	if !ok {
		return false, false
	}
	from, hasFrom := version(a.From)
	upto, hasUpto := version(a.Upto)
	return !(hasFrom && compare(v, from) < 0 || hasUpto && compare(v, upto) > 0), true
}

// ---- the copies held, and fetching

// How the last reading of a list went.
const (
	readOK     = "ok"
	readAbsent = "absent" // nothing is published there, and nothing was before
	readGone   = "gone"   // nothing is published there any more; the copy is kept
	readError  = "error"
)

// listCopy is what is kept on the flash drive, written only when the list changes.
type listCopy struct {
	Address string          `json:"address"`
	ETag    string          `json:"etag,omitempty"`
	List    json.RawMessage `json:"list"`
}

// listTry is the last reading, kept until a restart.
type listTry struct {
	At     time.Time `json:"at"`
	Read   time.Time `json:"read,omitzero"` // the last that gave the list
	Result string    `json:"result"`
	Error  string    `json:"error,omitempty"`
	Fails  int       `json:"fails,omitempty"` // tries in a row that did not reach it
}

type listFailing struct {
	Since time.Time `json:"since"`
}

func copyPath(src noticeSource) string {
	return filepath.Join(pluginDir, "notices-"+src.ID+".json")
}
func failingPath(src noticeSource) string {
	return filepath.Join(pluginDir, "notices-"+src.ID+"-failing.json")
}
func tryPath(src noticeSource) string { return filepath.Join(runDir, "notices-"+src.ID+".json") }

// readJSON reads one of the files above; false when there is none.
func readJSON(path string, v any) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	return err == nil, err
}

// held is the copy of one list; false when there is none that can be used.
func held(src noticeSource) (pluginList, listCopy, bool, error) {
	var c listCopy
	var l pluginList
	ok, err := readJSON(copyPath(src), &c)
	if ok && c.Address != src.Address {
		return l, listCopy{}, false, nil
	}
	if ok {
		l, err = parseList(c.List)
	}
	if err != nil {
		return pluginList{}, listCopy{}, false, fmt.Errorf("the copy of the %s on the flash drive cannot be used: %w", src.Label, err)
	}
	return l, c, ok, nil
}

// dropOff removes what was found by lists that are switched off, without a
// word: nothing about it became well. It returns what it removed.
func dropOff(set Settings, items map[string]*Item) (removed []string) {
	on := map[string]bool{}
	for _, src := range noticeSources {
		on[src.Label] = set.on(src)
	}
	for key, i := range items {
		// Other findings name sources too, ex. guides; only these come from a list.
		if i.check() == "plugin_list" && len(i.Sources) > 0 && !slices.ContainsFunc(i.Sources, func(r Ref) bool { return on[r.Name] }) {
			delete(items, key)
			removed = append(removed, key)
		}
	}
	return removed
}

// pruneLists drops everything kept of a list that is switched off.
func pruneLists(set Settings) error {
	var errs []error
	for _, src := range noticeSources {
		if set.on(src) {
			continue
		}
		for _, path := range []string{copyPath(src), failingPath(src), tryPath(src)} {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

var (
	listTimeout = 20 * time.Second
	transport   http.RoundTripper // nil: the usual one
	errAbsent   = errors.New("no list is published there")
	errSame     = errors.New("unchanged")
)

// download asks for the list: over https, from that host only. etag is what the
// copy held came with; errSame says that it still holds.
func download(ctx context.Context, address, etag string) (body []byte, tag string, err error) {
	client := &http.Client{Timeout: listTimeout, Transport: transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || r.URL.Scheme != "https" || r.URL.Host != via[0].URL.Host {
			return errors.New("redirected too often, to another host or away from https")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || req.URL.Scheme != "https" {
		return nil, "", errors.Join(errors.New("the address must begin with https://"), err)
	}
	req.Header.Set("User-Agent", "mos-server-checkup")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, "", errAbsent
	case res.StatusCode == http.StatusNotModified && etag != "":
		return nil, etag, errSame
	case res.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("the answer was %s", res.Status)
	}
	body, err = io.ReadAll(io.LimitReader(res.Body, listLimit+1))
	return body, res.Header.Get("ETag"), err
}

// fetchList takes a newer list from the address. It returns how that went.
func fetchList(ctx context.Context, src noticeSource) (string, error) {
	old, c, have, _ := held(src) // a copy that cannot be read is replaced
	body, tag, err := download(ctx, src.Address, c.ETag)
	switch {
	case errors.Is(err, errSame):
		return readOK, nil
	case errors.Is(err, errAbsent) && have:
		return readGone, nil
	case errors.Is(err, errAbsent):
		return readAbsent, nil
	case err != nil:
		return readError, err
	}
	l, err := parseList(body)
	if err != nil {
		return readError, err
	}
	if have && l.Serial < old.Serial {
		return readError, fmt.Errorf("the list there (number %d of %s) is older than the copy held (number %d of %s), so it is not taken", l.Serial, l.Updated, old.Serial, old.Updated)
	}
	out, err := json.Marshal(listCopy{src.Address, tag, body})
	if err != nil {
		return readError, err
	}
	if was, err := os.ReadFile(copyPath(src)); err == nil && bytes.Equal(was, out) {
		return readOK, nil
	}
	if err := replaceFile(copyPath(src), out, 0o600); err != nil {
		return readError, err
	}
	return readOK, nil
}

// refreshLists reads each list that is on and due, or all that are on when asked
// for now. Why a reading failed is kept for the page and the rule; only a failure
// to keep that is returned.
func refreshLists(ctx context.Context, set Settings, asked bool, now time.Time) error {
	errs := []error{pruneLists(set)}
	for _, src := range noticeSources {
		if set.on(src) {
			errs = append(errs, refreshList(ctx, src, asked, now))
		}
	}
	return errors.Join(errs...)
}

func refreshList(ctx context.Context, src noticeSource, asked bool, now time.Time) error {
	var last listTry
	ok, _ := readJSON(tryPath(src), &last)
	if ok && !asked {
		wait := listAgain
		if last.Result == readError {
			wait = listRetry
			// Not read since the start, ex. a check before the network was up: soon
			// again, then less often. A little early counts, as cron is not exact.
			if last.Read.IsZero() {
				wait = min(listSoon<<min(max(last.Fails-1, 0), 10), listRetry) - 30*time.Second
			}
		}
		if now.Sub(last.At) >= 0 && now.Sub(last.At) < wait {
			return nil
		}
	}
	result, why := fetchList(ctx, src)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	fails := 0
	if result == readError {
		fails = last.Fails + 1
	}
	last = listTry{At: now, Read: last.Read, Result: result, Fails: fails}
	switch {
	case result == readOK:
		last.Read = now
	case why != nil:
		last.Error = clip(plain(why.Error()), 200)
	}
	b, err := json.Marshal(last)
	if err != nil {
		return err
	}
	if err := replaceFile(tryPath(src), b, 0o600); err != nil {
		return err
	}
	// Kept over a restart, and written only when it begins or ends.
	var failing listFailing
	had, _ := readJSON(failingPath(src), &failing)
	switch {
	case result != readError:
		if err := os.Remove(failingPath(src)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	case !had:
		b, err := json.Marshal(listFailing{now})
		if err != nil {
			return err
		}
		return replaceFile(failingPath(src), b, 0o600)
	}
	return nil
}

// listView is what the page shows about one list.
type listView struct {
	ID      string     `json:"id"`
	Label   string     `json:"label"`
	Keeper  string     `json:"keeper"`
	Address string     `json:"address"`
	State   string     `json:"state"` // off, new, ok, absent, gone, error
	Read    *time.Time `json:"read,omitempty"`
	Updated string     `json:"updated,omitempty"` // of the copy held
	Entries int        `json:"entries"`
	Refused int        `json:"refused,omitempty"`
	Error   string     `json:"error,omitempty"`
}

func viewLists(set Settings) []listView {
	var out []listView
	for _, src := range noticeSources {
		v := listView{ID: src.ID, Label: src.Label, Keeper: src.Keeper, Address: src.Address, State: "off"}
		if set.on(src) {
			v.State = "new"
			l, _, have, err := held(src)
			if have {
				v.Updated, v.Entries, v.Refused = l.Updated, len(l.Entries), len(l.Refused)
			}
			var last listTry
			if ok, _ := readJSON(tryPath(src), &last); ok {
				v.State, v.Error = last.Result, last.Error
				if !last.Read.IsZero() {
					v.Read = &last.Read
				}
			}
			if err != nil {
				v.State, v.Error = readError, clip(plain(err.Error()), 200)
			}
		}
		out = append(out, v)
	}
	return out
}

// listWarnings are the lists that could not be read, in words. One that was never
// published is not among them.
func listWarnings(views []listView) (out []string) {
	for _, v := range views {
		kept := "There is no earlier copy, so its entries are not known."
		if v.Updated != "" {
			kept = "The copy dated " + v.Updated + " is used."
		}
		switch v.State {
		case readGone:
			out = append(out, fmt.Sprintf("The %s is not published any more. The copy dated %s is used.", v.Label, v.Updated))
		case readError:
			out = append(out, fmt.Sprintf("The %s could not be read: %s. %s", v.Label, v.Error, kept))
		}
		if v.Refused > 0 {
			out = append(out, fmt.Sprintf("%d entries of the %s cannot be understood and are not used; update Server Checkup, or tell whoever keeps the list.", v.Refused, v.Label))
		}
	}
	return out
}
