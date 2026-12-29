// A web page user with a name that is tried first.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
)

func init() {
	register(Rule{
		ID: "user_name", Level: levelAdvice,
		Title:  "A user of the web page has a common name",
		Why:    "Whoever tries to get in starts with names like admin, so only the password is left to guess.",
		Fix:    "Add a user with a name of your own, log in as it, and remove the common one.",
		Link:   "/mosSettings/users",
		Source: "https://wstg.owasp.org/v4.2/4-Web_Application_Security_Testing/04-Authentication_Testing/02-Testing_for_Default_Credentials/",
		Find: func(_ context.Context) ([]Found, error) {
			b, err := read("/boot/config/api/users.json")
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			var users []struct{ Username string }
			if err == nil {
				err = json.Unmarshal(b, &users)
			}
			if err != nil {
				return nil, errors.New("MOS's list of users cannot be read") // no content in the message
			}
			var found []Found
			for _, u := range users {
				switch strings.ToLower(u.Username) {
				case "admin", "administrator":
					found = append(found, Found{ID: u.Username, What: "There is a user named " + u.Username + "."})
				}
			}
			return found, nil
		},
		Tests: []Case{
			{Name: "admin", Files: map[string]string{"boot/config/api/users.json": `[{"username":"admin"}]`}, Want: "named admin"},
			{Name: "own name", Files: map[string]string{"boot/config/api/users.json": `[{"username":"robin"}]`}},
		},
	})
}
