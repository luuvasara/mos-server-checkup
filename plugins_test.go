package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// entry is one good entry about a made-up plugin, with fields changed.
func entry(change map[string]any) map[string]any {
	e := map[string]any{"id": "thing", "repository": "https://git.example/acme/thing", "affected": map[string]any{"all": true},
		"state": "vulnerable", "date": "2026-12-30", "reason": "A made-up fault.", "source": "https://git.example/acme/thing/issues/1",
		"instead": "Update it."}
	for k, v := range change {
		e[k] = v
	}
	return e
}

func listOf(serial int, entries ...map[string]any) string {
	if entries == nil {
		entries = []map[string]any{}
	}
	b, err := json.Marshal(map[string]any{"schema": 1, "serial": serial, "updated": "2026-12-30", "entries": entries})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestListRefusedAsAWhole(t *testing.T) {
	good := listOf(2, entry(nil))
	if l, err := parseList([]byte(good)); err != nil || len(l.Entries) != 1 || len(l.Refused) != 0 {
		t.Fatalf("the good list: %v %v %v", l.Entries, l.Refused, err)
	}
	for name, text := range map[string]string{
		"nothing":         "",
		"a web page":      "<html>",
		"cut off":         good[:len(good)-3],
		"two lists":       good + good,
		"no schema":       `{"serial":1,"updated":"2026-12-30","entries":[]}`,
		"another schema":  strings.Replace(good, `"schema":1`, `"schema":2`, 1),
		"unknown field":   strings.Replace(good, `"serial"`, `"everything":true,"serial"`, 1),
		"no serial":       strings.Replace(good, `"serial":2`, `"serial":0`, 1),
		"no date":         strings.Replace(good, `"updated":"2026-12-30"`, `"updated":""`, 1),
		"no entries":      `{"schema":1,"serial":1,"updated":"2026-12-30"}`,
		"too large":       good + strings.Repeat(" ", listLimit),
		"too many":        listOf(1, slices.Repeat([]map[string]any{entry(nil)}, listMost+1)...),
		"entries no list": `{"schema":1,"serial":1,"updated":"2026-12-30","entries":{}}`,
	} {
		if _, err := parseList([]byte(text)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func TestListEntryRefused(t *testing.T) {
	for name, change := range map[string]map[string]any{
		"wildcard":            {"repository": "https://git.example/acme/*"},
		"a whole account":     {"repository": "https://git.example/acme"},
		"a whole host":        {"repository": "https://git.example"},
		"no address":          {"repository": ""},
		"name only":           {"repository": "thing"},
		"a question":          {"repository": "https://git.example/acme/thing?x=1"},
		"unknown state":       {"state": "bad"},
		"no versions":         {"affected": map[string]any{}},
		"all and a range":     {"affected": map[string]any{"all": true, "upto": "1.0"}},
		"a range backwards":   {"affected": map[string]any{"from": "2.0", "upto": "1.0"}},
		"a version in words":  {"affected": map[string]any{"upto": "latest"}},
		"no reason":           {"reason": " "},
		"nothing instead":     {"instead": ""},
		"source not https":    {"source": "javascript:alert(1)"},
		"no date":             {"date": "soon"},
		"unknown condition":   {"when": map[string]any{"kernel": "6.1"}},
		"empty condition":     {"when": map[string]any{}},
		"unknown field":       {"only_on": "x"},
		"id with other signs": {"id": "a:b"},
	} {
		l, err := parseList([]byte(listOf(1, entry(change))))
		if err != nil || len(l.Entries) != 0 || len(l.Refused) != 1 {
			t.Errorf("%s: %v %v %v", name, l.Entries, l.Refused, err)
		}
	}
	l, err := parseList([]byte(listOf(1, entry(nil), entry(nil))))
	if err != nil || len(l.Entries) != 1 || len(l.Refused) != 1 {
		t.Errorf("an id twice: %v %v %v", l.Entries, l.Refused, err)
	}
}

func TestRepositorySpellings(t *testing.T) {
	want, _ := repoKey("https://git.example/acme/thing")
	for _, s := range []string{"https://git.example/acme/thing.git", "https://git.example/acme/thing/", "https://GIT.example/Acme/Thing",
		"https://git.example/acme/thing.git/", "http://git.example/acme/thing", "https://git.example:443/acme/thing", "http://git.example:80/acme/thing", " https://git.example/acme/thing.GIT "} {
		if got, ok := repoKey(s); !ok || got != want {
			t.Errorf("%q: %q %v", s, got, ok)
		}
	}
	for _, s := range []string{"https://git.example/acme/thing2", "https://git.example/acme/thin", "https://other.example/acme/thing", "https://git.example/x/acme/thing", "https://git.example:8443/acme/thing", "https://git.example:80/acme/thing"} {
		if got, _ := repoKey(s); got == want {
			t.Errorf("%q is taken for the same", s)
		}
	}
}

func TestVersions(t *testing.T) {
	for _, c := range []struct {
		from, upto, have string
		yes, known       bool
	}{
		{"", "2026.1228.1", "2026.1228.1", true, true},
		{"", "2026.1228.1", "2026.1229.1", false, true},
		{"", "2026.1228.1", "2026.999.9", true, true},
		{"1.2", "", "1.10", true, true},
		{"1.2", "", "1.1.9", false, true},
		{"1.0", "1.4", "v1.4.0", true, true},
		{"", "1.4", "1.4.1", false, true},
		{"", "1.4", "", false, false},
		{"", "1.4", "main", false, false},
	} {
		yes, known := Affected{From: c.from, Upto: c.upto}.covers(c.have)
		if yes != c.yes || known != c.known {
			t.Errorf("%+v: %v %v", c, yes, known)
		}
	}
	if yes, _ := (Affected{All: true}).covers("anything"); !yes {
		t.Error("all versions")
	}
}

// web is the network: an address answers as set here, any other with 404.
type web struct {
	pages map[string]page
	asked []*http.Request
}

type page struct {
	status               int
	body, etag, location string
	err                  error
}

func (w *web) RoundTrip(r *http.Request) (*http.Response, error) {
	w.asked = append(w.asked, r)
	p, ok := w.pages[r.URL.String()]
	if !ok {
		p = page{status: 404}
	}
	if p.err != nil {
		return nil, p.err
	}
	if p.etag != "" && r.Header.Get("If-None-Match") == p.etag {
		p.status, p.body = 304, ""
	}
	res := &http.Response{StatusCode: p.status, Status: fmt.Sprintf("%d %s", p.status, http.StatusText(p.status)),
		Header: http.Header{}, Body: io.NopCloser(strings.NewReader(p.body)), Request: r}
	if p.etag != "" {
		res.Header.Set("ETag", p.etag)
	}
	if p.location != "" {
		res.Header.Set("Location", p.location)
	}
	return res, nil
}

var mosList, ownList = noticeSources[0], noticeSources[1]

// publish puts a list at a source's address.
func (b *box) publish(src noticeSource, serial int, entries ...map[string]any) {
	b.web.pages[src.Address] = page{status: 200, body: listOf(serial, entries...)}
}

// listBox is a box where only the plugin lists are looked at.
func listBox(t *testing.T) *box {
	b := newBox(t)
	b.switches(true, true)
	return b
}

func (b *box) switches(mos, own bool) {
	b.write(filepath.Join(pluginDir, "settings.json"), fmt.Sprintf(`{"notices_mos":%v,"notices_luuvasara":%v,"disks":false,"pools":false,"containers":false,"jobs":false,"ups":false,"space":false,"configuration":false}`, mos, own))
}

func (b *box) plugin(name, repository, tag string) {
	b.write(filepath.Join(b.dir, pluginsDir, name, "template.json"), fmt.Sprintf(`{"name":%q,"repository":%q,"tag":%q}`, name, repository, tag))
}

// checks runs n checks. anew: each reads the lists again, as "Check now" does.
func (b *box) checks(n int) { b.run(n, false) }
func (b *box) anew(n int)   { b.run(n, true) }

func (b *box) run(n int, asked bool) {
	b.t.Helper()
	for range n {
		if err := check(context.Background(), io.Discard, asked); err != nil {
			b.t.Fatal(err)
		}
	}
}

func (b *box) item(key string) *Item {
	b.t.Helper()
	s, err := readState()
	if err != nil {
		b.t.Fatal(err)
	}
	return s.Items[key]
}

// about counts the notifications whose title or text has all of the words.
func (b *box) about(words ...string) (n int) {
	for _, m := range b.sent {
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(m, w) }) {
			n++
		}
	}
	return n
}

func view(t *testing.T, src noticeSource) listView {
	t.Helper()
	set, err := readSettings()
	if err != nil {
		t.Fatal(err)
	}
	v := viewLists(set)
	return v[slices.IndexFunc(v, func(v listView) bool { return v.ID == src.ID })]
}

func TestPluginOfEachStateIsToldOnce(t *testing.T) {
	var entries []map[string]any
	for _, s := range []string{stateOutdated, stateVulnerable, stateRogue} {
		entries = append(entries, entry(map[string]any{"id": s, "state": s, "repository": "https://git.example/acme/" + s}))
	}
	b := listBox(t)
	b.publish(ownList, 1, entries...)
	for _, s := range []string{stateOutdated, stateVulnerable, stateRogue} {
		b.plugin("p-"+s, "https://git.example/Acme/"+s+".git", "1.0.0")
	}
	b.plugin("innocent", "https://git.example/acme/innocent", "1.0.0")
	// settings left behind by a removed plugin are no installation
	b.write(filepath.Join(b.dir, pluginsDir, "gone", "settings.json"), "{}")
	b.checks(4)
	for _, want := range []string{"normal|Plugin p-outdated is outdated|", "warning|Plugin p-vulnerable has a known fault or weakness|", "alert|Plugin p-rogue is listed as rogue|"} {
		if n := b.about(want, "1.0.0", "luuvasara list: A made-up fault.", "Update it.", "changes nothing"); n != 1 {
			t.Errorf("%s: %d\n%s", want, n, strings.Join(b.sent, "\n"))
		}
	}
	if len(b.sent) != 3 {
		t.Errorf("%q", b.sent)
	}
	i := b.item("plugin_list:p-rogue")
	if i == nil || i.Link != "/plugins" || i.Source != "" || len(i.Sources) != 1 || i.Level != levelError {
		t.Fatalf("%+v", i)
	}
	// a restart forgets /var/lib, not what was told
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}
	b.checks(3)
	if len(b.sent) != 3 {
		t.Errorf("told again after a restart: %q", b.sent[3:])
	}
	if err := os.RemoveAll(filepath.Join(b.dir, pluginsDir, "p-rogue")); err != nil {
		t.Fatal(err)
	}
	b.checks(1)
	if b.item("plugin_list:p-rogue") != nil || b.about("Well again", "p-rogue") != 1 {
		t.Errorf("after removal: %q", b.sent)
	}
}

func TestPluginInBothLists(t *testing.T) {
	b := listBox(t)
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.publish(mosList, 1, entry(map[string]any{"state": "vulnerable", "reason": "First account.", "source": "https://one.example/x"}))
	b.publish(ownList, 1, entry(map[string]any{"state": "rogue", "reason": "Second account.", "source": "https://two.example/y", "instead": "Remove it."}))
	b.checks(3)
	if len(b.sent) != 1 || b.about("alert|Plugin thing is listed as rogue", "MOS Hub list: First account.", "luuvasara list: Second account.", "Update it. Or: Remove it.") != 1 {
		t.Fatalf("%q", b.sent)
	}
	i := b.item("plugin_list:thing")
	want := []Ref{{"MOS Hub list", "https://one.example/x"}, {"luuvasara list", "https://two.example/y"}}
	if i == nil || !slices.Equal(i.Sources, want) {
		t.Fatalf("%+v", i)
	}
}

func TestPluginToldAgainOnlyWhenThereIsNews(t *testing.T) {
	b := listBox(t)
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.publish(ownList, 1, entry(nil))
	b.anew(3)
	// the same in the other list as well: no news
	b.publish(mosList, 1, entry(nil))
	b.anew(3)
	if len(b.sent) != 1 || len(b.item("plugin_list:thing").Sources) != 2 {
		t.Fatalf("%q", b.sent)
	}
	if b.about("MOS Hub list and luuvasara list: A made-up fault.") != 0 {
		t.Error("told again")
	}
	// a second fault in one list
	b.publish(ownList, 2, entry(nil), entry(map[string]any{"id": "other", "reason": "Another fault."}))
	b.anew(3)
	if len(b.sent) != 2 || b.about("Another fault.") != 1 {
		t.Fatalf("a new entry: %q", b.sent)
	}
	// a more serious state
	b.publish(mosList, 2, entry(map[string]any{"state": "rogue"}))
	b.anew(3)
	if len(b.sent) != 3 || b.about("alert|Plugin thing is listed as rogue") != 1 {
		t.Fatalf("worse: %q", b.sent)
	}
}

func TestPluginUnreadableRecordIsNotFine(t *testing.T) {
	b := listBox(t)
	b.publish(ownList, 1, entry(nil))
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.checks(2)
	if b.about("warning|Plugin thing") != 1 {
		t.Fatalf("%q", b.sent)
	}
	b.write(filepath.Join(b.dir, pluginsDir, "thing", "template.json"), "{")
	b.checks(3)
	if b.item("plugin_list:thing") == nil || b.about("Well again") != 0 {
		t.Errorf("an unreadable record counts as fine: %q", b.sent)
	}
	if b.about("Installed plugins could not be checked", "thing") != 1 {
		t.Errorf("not told: %q", b.sent)
	}
}

// A plugin built into the MOS image has a record with no repository: there is no
// address to compare, and nothing is wrong with it.
func TestPluginWithoutARepository(t *testing.T) {
	b := listBox(t)
	b.publish(ownList, 1, entry(nil))
	b.write(filepath.Join(b.dir, pluginsDir, "builtin", "template.json"), `{"repository":"","tag":"1.0.0"}`)
	b.checks(3)
	if b.about("Installed plugins could not be checked") != 0 || b.item("plugin_list:builtin") != nil {
		t.Errorf("a record without a repository is taken as a fault: %q", b.sent)
	}
}

// A record that holds no object is not a built-in plugin: it cannot be read.
func TestPluginRecordThatIsNoObject(t *testing.T) {
	b := listBox(t)
	b.publish(ownList, 1, entry(nil))
	for i, record := range []string{"null", " null\n", "[]", `""`, "3"} {
		b.write(filepath.Join(b.dir, pluginsDir, fmt.Sprintf("odd%d", i), "template.json"), record)
	}
	if _, broken, err := installed(); err != nil || len(broken) != 5 {
		t.Errorf("%q %v", broken, err)
	}
}

func TestPluginVersionThatCannotBeTold(t *testing.T) {
	b := listBox(t)
	b.publish(ownList, 1, entry(map[string]any{"affected": map[string]any{"upto": "1.4"}}))
	b.plugin("thing", "https://git.example/acme/thing", "main")
	b.checks(3)
	if b.about("could not be checked", "cannot be told") != 1 || b.about("Plugin thing") != 0 {
		t.Errorf("%q", b.sent)
	}
}

func TestPluginCondition(t *testing.T) {
	b := listBox(t)
	b.publish(ownList, 1, entry(map[string]any{"when": map[string]any{"docker_network": "ipvlan"}}))
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	// Docker off: no network is in use, and Docker is not asked
	b.checks(2)
	if len(b.sent) != 0 || len(b.calls) != 0 {
		t.Fatalf("%q %q", b.sent, b.calls)
	}
	b.write(dockerConf, `{"enabled":true}`)
	b.cmd["docker network ls --quiet --filter driver=ipvlan"] = answerOf{out: "\n"}
	b.checks(2)
	if len(b.sent) != 0 {
		t.Fatalf("without such a network: %q", b.sent)
	}
	b.cmd["docker network ls --quiet --filter driver=ipvlan"] = answerOf{out: "0123456789ab\n"}
	b.checks(2)
	if b.about("warning|Plugin thing") != 1 {
		t.Fatalf("with one: %q", b.sent)
	}
	b.cmd["docker network ls --quiet --filter driver=ipvlan"] = answerOf{code: 1}
	b.checks(3)
	if b.item("plugin_list:thing") == nil || b.about("Well again") != 0 || b.about("could not be checked", "networks") != 1 {
		t.Errorf("Docker silent: %q", b.sent)
	}
}

func TestPluginListAddresses(t *testing.T) {
	want := []string{"https://raw.githubusercontent.com/ich777/mos-templates/master/plugin-notices.json",
		"https://raw.githubusercontent.com/luuvasara/mos-templates/main/plugin-notices.json"}
	if len(noticeSources) != 2 || mosList.Address != want[0] || ownList.Address != want[1] {
		t.Fatal(noticeSources)
	}
	page, err := os.ReadFile("page/src/Plugin.vue")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range want {
		if !strings.Contains(string(page), a) {
			t.Error("the page does not name", a)
		}
	}
	if set := DefaultSettings(); !set.NoticesMOS || !set.NoticesOwn {
		t.Error("both are on by default")
	}
}

func TestPluginListNotPublished(t *testing.T) {
	b := listBox(t)
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.anew(4)
	v := view(t, ownList)
	if v.State != readAbsent || v.Updated != "" || v.Error != "" || len(listWarnings(viewLists(DefaultSettings()))) != 0 || len(b.sent) != 0 {
		t.Fatalf("%+v %q", v, b.sent)
	}
	r := b.web.asked[0]
	if r.Method != "GET" || r.URL.RawQuery != "" || r.Body != nil || r.UserAgent() != "mos-server-checkup" || r.Header.Get("Cookie") != "" || r.Header.Get("If-None-Match") != "" {
		t.Errorf("more than a download: %+v", r)
	}
}

func TestPluginListReadAndKept(t *testing.T) {
	b := listBox(t)
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.web.pages[ownList.Address] = page{status: 200, body: listOf(5, entry(nil)), etag: `"v5"`}
	b.checks(2)
	if v := view(t, ownList); v.State != readOK || v.Entries != 1 || v.Read == nil {
		t.Fatalf("%+v", v)
	}
	// once a day, not at every check
	if len(b.web.asked) != 2 {
		t.Fatalf("asked %d times for two lists", len(b.web.asked))
	}
	b.anew(1)
	last := b.web.asked[len(b.web.asked)-1]
	if last.Header.Get("If-None-Match") != `"v5"` || view(t, ownList).State != readOK || view(t, ownList).Entries != 1 {
		t.Fatalf("%v %+v", last.Header, view(t, ownList))
	}
	for name, c := range map[string]struct {
		p    page
		want string
	}{
		"server error": {page{status: 500}, "500"},
		"no network":   {page{err: errors.New("no route")}, "no route"},
		"a page":       {page{status: 200, body: "<html>"}, "broken"},
		"too large":    {page{status: 200, body: strings.Repeat(" ", listLimit+10)}, "larger"},
		"schema":       {page{status: 200, body: `{"schema":9}`}, "schema 9"},
		"older":        {page{status: 200, body: listOf(4)}, "older"},
		"another host": {page{status: 302, location: "https://other.example/list"}, "another host"},
		"plain http":   {page{status: 302, location: "http://raw.githubusercontent.com/x"}, "away from https"},
		"unasked same": {page{status: 206}, "206"},
	} {
		b.web.pages["https://other.example/list"] = page{status: 200, body: listOf(9)}
		b.web.pages[ownList.Address] = c.p
		b.anew(1)
		v := view(t, ownList)
		if v.State != readError || !strings.Contains(v.Error, c.want) || v.Entries != 1 {
			t.Errorf("%s: %+v", name, v)
		}
		if view(t, mosList).State != readAbsent {
			t.Errorf("%s: the other list is affected", name)
		}
	}
	for _, r := range b.web.asked {
		if r.URL.Host != "raw.githubusercontent.com" || r.URL.Scheme != "https" {
			t.Error("asked", r.URL)
		}
	}
	// published no more: the copy stays, and it is said
	delete(b.web.pages, ownList.Address)
	b.anew(3)
	v := view(t, ownList)
	set, _ := readSettings()
	if w := listWarnings(viewLists(set)); v.State != readGone || v.Entries != 1 || len(w) != 1 || !strings.Contains(w[0], "not published any more") {
		t.Fatalf("%+v %q", v, w)
	}
	if b.item("plugin_list:thing") == nil || b.about("Well again") != 0 {
		t.Errorf("the entries were dropped: %q", b.sent)
	}
}

func TestPluginListFailingLong(t *testing.T) {
	b := listBox(t)
	b.web.pages[ownList.Address] = page{status: 500}
	clock := clockNow
	defer func() { clockNow = clock }()
	now := time.Now()
	set, _ := readSettings()
	refresh := func(at time.Time) {
		t.Helper()
		if err := refreshLists(context.Background(), set, false, at); err != nil {
			t.Fatal(err)
		}
	}
	refresh(now)
	clockNow = func() time.Time { return now.Add(6 * 24 * time.Hour) }
	if _, err := findPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
	clockNow = func() time.Time { return now.Add(8 * 24 * time.Hour) }
	if _, err := findPlugins(context.Background()); err == nil || !strings.Contains(err.Error(), "luuvasara list has not been read") {
		t.Fatal(err)
	}
	// while nothing was read since the start a failure is tried again soon, then
	// less and less often, never less than every six hours
	now = now.Add(10 * 24 * time.Hour)
	if err := os.Remove(tryPath(ownList)); err != nil {
		t.Fatal(err)
	}
	b.switches(false, true)
	set, _ = readSettings()
	refresh(now)
	for _, wait := range []time.Duration{10 * time.Minute, 20 * time.Minute, 40 * time.Minute, 80 * time.Minute, 160 * time.Minute, 320 * time.Minute, 6 * time.Hour, 6 * time.Hour} {
		n := len(b.web.asked)
		refresh(now.Add(wait - time.Minute))
		if len(b.web.asked) != n {
			t.Fatalf("tried again before %v", wait)
		}
		// cron comes a moment early now and then
		now = now.Add(wait - time.Second)
		refresh(now)
		if len(b.web.asked) != n+1 {
			t.Fatalf("not tried again after %v", wait)
		}
	}
	// once read, a good answer holds a day and a failure six hours
	b.publish(ownList, 1)
	now = now.Add(6 * time.Hour)
	refresh(now)
	if _, err := findPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.web.pages[ownList.Address] = page{status: 500}
	now = now.Add(24 * time.Hour)
	refresh(now)
	n := len(b.web.asked)
	refresh(now.Add(5 * time.Hour))
	if len(b.web.asked) != n {
		t.Fatal("after a reading, tried again before six hours")
	}
	refresh(now.Add(6 * time.Hour))
	if len(b.web.asked) != n+1 {
		t.Fatal("not tried again after six hours")
	}
}

// After a restart only the flash drive knows what was told, and of which list.
func TestPluginListSwitchedOffAfterARestart(t *testing.T) {
	b := listBox(t)
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.publish(ownList, 1, entry(nil))
	b.checks(2)
	if len(b.sent) != 1 {
		t.Fatalf("%q", b.sent)
	}
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}
	b.switches(true, false)
	b.checks(2)
	if b.item("plugin_list:thing") != nil || b.about("Well again") != 0 {
		t.Fatalf("%q", b.sent)
	}
}

func TestPluginListSwitchedOff(t *testing.T) {
	b := listBox(t)
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.plugin("two", "https://git.example/acme/two", "1.0.0")
	b.publish(ownList, 1, entry(nil))
	b.publish(mosList, 1, entry(map[string]any{"repository": "https://git.example/acme/two"}))
	b.checks(2)
	if len(b.sent) != 2 {
		t.Fatalf("%q", b.sent)
	}
	b.switches(true, false)
	b.web.asked = nil
	b.anew(1)
	if b.item("plugin_list:thing") != nil || b.item("plugin_list:two") == nil || len(b.sent) != 2 || view(t, ownList).State != "off" || b.about("Well again") != 0 {
		t.Fatalf("one off: %q", b.sent)
	}
	for _, path := range []string{copyPath(ownList), tryPath(ownList), failingPath(ownList)} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Error("still there:", path)
		}
	}
	if len(b.web.asked) != 1 || b.web.asked[0].URL.String() != mosList.Address {
		t.Error("asked for the list that is off")
	}
	b.switches(false, false)
	b.web.asked = nil
	b.anew(1)
	if b.item("plugin_list:two") != nil || len(b.web.asked) != 0 || view(t, mosList).State != "off" {
		t.Fatalf("both off: %q", b.sent)
	}
}

func TestPluginListCopyDamaged(t *testing.T) {
	b := listBox(t)
	b.publish(ownList, 1, entry(nil))
	b.plugin("thing", "https://git.example/acme/thing", "1.0.0")
	b.checks(2)
	b.write(copyPath(ownList), "{")
	b.checks(3)
	if b.item("plugin_list:thing") == nil || b.about("Well again") != 0 || b.about("could not be checked", "flash drive") != 1 {
		t.Errorf("%q", b.sent)
	}
	// the next reading puts it right
	b.anew(1)
	if view(t, ownList).State != readOK {
		t.Errorf("%+v", view(t, ownList))
	}
}

func TestSSHAccessIsNamedWhereInstalled(t *testing.T) {
	i := slices.IndexFunc(rules, func(r Rule) bool { return r.ID == "ssh_password" })
	var c Case
	for _, c = range rules[i].Tests {
		if c.Want != "" {
			break
		}
	}
	found, err := runCase(t, rules[i], c)
	if err != nil || len(found) != 1 || found[0].Link != "" {
		t.Fatal(found, err)
	}
	files := map[string]string{"boot/optional/plugins/ssh-access/template.json": "{}"}
	for k, v := range c.Files {
		files[k] = v
	}
	c.Files = files
	found, err = runCase(t, rules[i], c)
	if err != nil || len(found) != 1 || found[0].Link != "/plugins/ssh-access" || !strings.Contains(found[0].Do, "SSH Access") {
		t.Fatal(found, err)
	}
}
