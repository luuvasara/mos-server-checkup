// Installed plugins against the list of those known to be outdated, vulnerable
// or rogue. It warns; it never removes, blocks or updates a plugin.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const pluginRule = "plugin_list"

// pluginsDir is where MOS records what is installed: NAME/template.json.
const pluginsDir = "/boot/optional/plugins"

func init() {
	register(Rule{
		ID: "plugin_list", Level: levelWarning,
		Title: "Installed plugins",
		Why:   "MOS has no way of its own to retire or block a plugin: one with a known fault stays installed and keeps running.",
		Fix:   "Look at the plugin on MOS's Plugins page.",
		Link:  "/plugins",
		Find:  findPlugins,
		Tests: []Case{
			{Name: "a listed plugin", Files: caseFiles("https://git.example/acme/thing.git/"), Want: "thing 1.0.0 is installed"},
			{Name: "another repository", Files: caseFiles("https://git.example/other/thing")},
			{Name: "no plugins"},
		},
	})
}

// caseFiles is a made-up server with one plugin and a copy of a list that names acme/thing.
func caseFiles(repository string) map[string]string {
	return map[string]string{
		"boot/optional/plugins/thing/template.json": `{"repository":"` + repository + `","tag":"1.0.0"}`,
		"boot/optional/plugins/server-checkup/notices-luuvasara.json": `{"address":"` + noticeSources[1].Address + `","list":{"schema":1,"serial":1,"updated":"2026-12-30","entries":[
			{"id":"thing-old","repository":"https://git.example/acme/thing","affected":{"all":true},"state":"vulnerable","date":"2026-12-30",
			"reason":"A made-up fault.","source":"https://git.example/acme/thing/issues/1","instead":"Update it."}]}}`,
	}
}

// partly is an error that leaves the other findings valid: only those of unsure
// keys are kept as they were, the rest of what is not found is well.
type partly struct {
	why    []string
	unsure map[string]bool
}

func (p *partly) Error() string { return strings.Join(p.why, "; ") }

type installedPlugin struct{ name, repository, version string }

// installed reads what is installed. A plugin whose record cannot be read is
// named in broken: it is not checked, which must not read as fine. One built
// into the MOS image records an empty repository: it has no address to compare.
func installed() (list []installedPlugin, broken []string, err error) {
	entries, err := os.ReadDir(onServer(pluginsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("the installed plugins cannot be listed: %w", err)
	}
	for _, d := range entries {
		b, err := read(filepath.Join(pluginsDir, d.Name(), "template.json"))
		if !d.IsDir() || errors.Is(err, fs.ErrNotExist) {
			continue // settings left behind, not an installed plugin
		}
		var record *struct{ Repository, Tag string } // stays nil for "null"
		if err == nil {
			err = json.Unmarshal(b, &record)
		}
		if err != nil || record == nil {
			broken = append(broken, d.Name())
			continue
		}
		t := *record
		if t.Repository == "" {
			continue
		}
		key, ok := repoKey(t.Repository)
		if !ok {
			broken = append(broken, d.Name())
			continue
		}
		list = append(list, installedPlugin{d.Name(), key, t.Tag})
	}
	return list, broken, nil
}

// networkExists says whether Docker has a network of this kind. With Docker
// switched off none is in use.
func networkExists(ctx context.Context, kind string) (bool, error) {
	on, err := enabled(dockerConf)
	if err != nil || !on {
		return false, err
	}
	out, err := output(ctx, "docker", "network", "ls", "--quiet", "--filter", "driver="+kind)
	if err != nil {
		return false, fmt.Errorf("Docker cannot be asked about its networks: %w", err)
	}
	return strings.TrimSpace(out) != "", nil
}

// match is an entry that applies to an installed plugin, and the lists it is in.
type match struct {
	Entry
	list string
}

var seriousness = map[string]int{stateOutdated: 1, stateVulnerable: 2, stateRogue: 3}

// finding words everything the lists say about one installed plugin: one
// finding and one notification, at the level of the most serious entry.
func finding(p installedPlugin, matches []match) Found {
	name := clip(plain(p.name), 50)
	f := Found{ID: clean(p.name), Link: "/plugins"}
	worst := 0
	perList := map[string]int{}
	var says, do []string
	lists := map[string][]string{} // text: the lists that say it
	for _, m := range matches {
		worst = max(worst, seriousness[m.State])
		perList[m.list]++
		text := fmt.Sprintf("%s (listed %s).", clip(plain(m.Reason), 160), m.Date)
		if lists[text] == nil {
			says = append(says, text)
		}
		if !slices.Contains(lists[text], m.list) {
			lists[text] = append(lists[text], m.list)
		}
		advice := clip(plain(m.Instead), 120)
		if m.Fixed != "" {
			advice += " Fixed in version " + m.Fixed + "."
		}
		if !slices.Contains(do, advice) {
			do = append(do, advice)
		}
		ref := Ref{m.list, m.Source}
		if !slices.Contains(f.Sources, ref) {
			f.Sources = append(f.Sources, ref)
		}
	}
	switch worst {
	case 1:
		f.Title, f.Level, f.Announce = "Plugin "+name+" is outdated", levelAdvice, true
		f.Why = "Its version is listed as out of date."
	case 2:
		f.Title, f.Level = "Plugin "+name+" has a known fault or weakness", levelWarning
		f.Why = "It can harm this server or what runs on it."
	default:
		f.Title, f.Level = "Plugin "+name+" is listed as rogue", levelError
		f.Why = "It is reported to act against the server's owner."
	}
	// Told again when the state gets worse, or one list names more about it. The
	// same thing appearing in the other list as well is not news.
	more := 0
	for _, n := range perList {
		more = max(more, n)
	}
	f.Rank = 100*worst + min(more, 99)
	tag := clip(plain(p.version), 30)
	if tag == "" {
		tag = "(version unknown)"
	}
	f.What = name + " " + tag + " is installed."
	for _, text := range says {
		f.What += " " + strings.Join(lists[text], " and ") + ": " + text
	}
	f.Do = strings.Join(do, " Or: ") + " Remove or update it on MOS's Plugins page; Server Checkup changes nothing."
	return f
}

func findPlugins(ctx context.Context) ([]Found, error) {
	set, _ := readSettings() // a damaged file is told of by the check itself
	list, broken, err := installed()
	if err != nil {
		return nil, err
	}
	problems := &partly{unsure: map[string]bool{}}
	unsure := func(name string) { problems.unsure[pluginRule+":"+clean(name)] = true }
	type one struct {
		label   string
		entries []Entry
	}
	var all []one
	for _, src := range noticeSources {
		if !set.on(src) {
			continue
		}
		l, _, _, listErr := held(src)
		if listErr != nil {
			problems.why = append(problems.why, listErr.Error())
		}
		if n := len(l.Refused); n > 0 {
			problems.why = append(problems.why, fmt.Sprintf("%d entries of the %s cannot be understood and are not used (%s)", n, src.Label, l.Refused[0]))
		}
		if listErr != nil || len(l.Refused) > 0 {
			for _, p := range list {
				unsure(p.name) // what was told of it may not be called well
			}
		}
		var failing listFailing
		if ok, _ := readJSON(failingPath(src), &failing); ok && clockNow().Sub(failing.Since) > listStale {
			problems.why = append(problems.why, "the "+src.Label+" has not been read since "+failing.Since.Format("2 Jan")+", so new entries of it are not seen")
		}
		all = append(all, one{src.Label, l.Entries})
	}
	for _, name := range broken {
		problems.why = append(problems.why, "the record of the plugin "+clip(plain(name), 50)+" (template.json) cannot be read")
		unsure(name)
	}
	var found []Found
	asked := map[string]error{}
	exists := map[string]bool{}
	for _, p := range list {
		var matches []match
		for _, l := range all {
			for _, e := range l.entries {
				if key, _ := repoKey(e.Repository); key != p.repository {
					continue
				}
				yes, known := e.Affected.covers(p.version)
				if !known {
					problems.why = append(problems.why, fmt.Sprintf("whether %s %q is affected cannot be told from its version", clip(plain(p.name), 50), clip(plain(p.version), 30)))
					unsure(p.name)
				}
				if !yes {
					continue
				}
				if e.When != nil {
					kind := e.When.DockerNetwork
					if _, done := asked[kind]; !done {
						exists[kind], asked[kind] = networkExists(ctx, kind)
						if asked[kind] != nil {
							problems.why = append(problems.why, asked[kind].Error())
						}
					}
					if asked[kind] != nil {
						unsure(p.name)
					}
					if !exists[kind] {
						continue
					}
				}
				matches = append(matches, match{e, l.label})
			}
		}
		if len(matches) > 0 {
			found = append(found, finding(p, matches))
		}
	}
	if len(problems.why) == 0 {
		return found, nil
	}
	return found, problems
}
