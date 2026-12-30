// No scheduled copy of the settings on the boot stick.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
)

func init() {
	register(Rule{
		ID: "settings_backup", Level: levelAdvice,
		Title:  "The settings are not backed up on a schedule",
		Why:    "Pools, shares, users and containers are set up in files on the boot stick. If the stick fails and there is no copy, they are set up again by hand.",
		Fix:    "Install MOS Backup and switch the schedule of the boot backup on, to a pool. If you copy /boot another way, press Ignore.",
		Link:   "/mosHub",
		Source: "https://github.com/mos-nas/mos-docs/blob/master/docs/Plugins/MOS-Backup-Plugin.md",
		Find: func(_ context.Context) ([]Found, error) {
			b, err := read("/boot/optional/plugins/backup/settings.json")
			none := []Found{{What: "MOS Backup has no schedule for the boot stick here."}}
			if errors.Is(err, fs.ErrNotExist) {
				return none, nil
			}
			type part struct {
				Destination string
				Schedule    struct{ Enabled bool }
			}
			var s struct {
				All  part `json:"backup_all"`
				Boot part `json:"boot"`
			}
			if err == nil {
				err = json.Unmarshal(b, &s)
			}
			if err != nil {
				return nil, err
			}
			if s.All.Schedule.Enabled || s.Boot.Schedule.Enabled {
				// MOS Backup leaves the stick out, on either schedule, without a destination.
				if s.Boot.Destination == "" {
					return []Found{{What: "MOS Backup has a schedule, but nowhere to copy the boot stick to."}}, nil
				}
				return nil, nil
			}
			return none, nil
		},
		Tests: []Case{
			{Name: "nothing set up", Want: "no schedule"},
			{Name: "schedule off", Files: map[string]string{"boot/optional/plugins/backup/settings.json": `{"boot":{"schedule":{"enabled":false}}}`}, Want: "no schedule"},
			{Name: "schedule on", Files: map[string]string{"boot/optional/plugins/backup/settings.json": `{"boot":{"destination":"/mnt/a/copies","schedule":{"enabled":true}}}`}},
			{Name: "everything on a schedule", Files: map[string]string{"boot/optional/plugins/backup/settings.json": `{"backup_all":{"schedule":{"enabled":true}},"boot":{"destination":"/mnt/a/copies"}}`}},
			{Name: "a schedule, the stick left out", Files: map[string]string{"boot/optional/plugins/backup/settings.json": `{"backup_all":{"schedule":{"enabled":true}},"boot":{"destination":""},"appdata":{"destination":"/mnt/a/copies"}}`}, Want: "nowhere to copy"},
		},
	})
}
