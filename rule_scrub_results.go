// What the Scrub and Self-Test plugin found and has not seen mended. It tells its
// findings itself, so here they are only shown.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
)

const scrubResults = "/boot/optional/plugins/scrub-self-test/results.json"

func init() {
	register(Rule{
		ID: "scrub_self_test", Level: levelAdvice,
		Title:  "A scrub or self-test found a problem",
		Why:    "Damaged data or a failing drive is best dealt with while a good copy still exists.",
		Fix:    "Open Scrub and Self-Test, which tells what to do for each finding.",
		Link:   "/plugins/scrub-self-test",
		Source: "https://github.com/luuvasara/mos-scrub-self-test",
		Find: func(_ context.Context) ([]Found, error) {
			b, err := read(scrubResults)
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil // not installed, or it has not run yet
			}
			var results struct {
				Version  int
				Problems []struct{ Key, Title, Happened string }
			}
			if err == nil {
				err = json.Unmarshal(b, &results)
			}
			if err == nil && results.Version != 1 {
				err = fmt.Errorf("its form is version %d, and only 1 is known", results.Version)
			}
			if err != nil {
				return nil, fmt.Errorf("%s cannot be read: %w", scrubResults, err)
			}
			var found []Found
			for _, p := range results.Problems {
				found = append(found, Found{ID: p.Key, What: p.Title + ": " + p.Happened})
			}
			return found, nil
		},
		Tests: []Case{
			{Name: "not installed"},
			{Name: "nothing open", Files: map[string]string{"boot/optional/plugins/scrub-self-test/results.json": `{"version":1,"problems":[]}`}},
			{Name: "a damaged pool", Files: map[string]string{"boot/optional/plugins/scrub-self-test/results.json": `{"version":1,"problems":[{"key":"pool:ZFS:tank","title":"Pool tank: damaged data","level":"error","happened":"2 errors.","do":"Look."}]}`}, Want: "Pool tank: damaged data: 2 errors."},
		},
	})
}
