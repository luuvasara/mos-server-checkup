// Container logs that grow without a limit.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// inspectLogs is the question to Docker, as the tests know it.
const inspectLogs = `docker inspect --type container --format {{.Name}}|{{.HostConfig.LogConfig.Type}}|{{index .HostConfig.LogConfig.Config "max-size"}}|{{.LogPath}}`

func init() {
	register(Rule{
		ID: "container_logs", Level: levelAdvice,
		Title:  "Container logs have no size limit",
		Why:    "Docker keeps everything a container prints, without end unless a size is set; a talkative one fills the disk its folder is on.",
		Fix:    "Set a size for new containers in the Docker options, ex. --log-opt max-size=10m --log-opt max-file=3, and recreate the containers.",
		Link:   "/docker",
		Source: "https://docs.docker.com/engine/logging/drivers/json-file/",
		Find: func(ctx context.Context) ([]Found, error) {
			on, err := enabled(dockerConf)
			if err != nil || !on {
				return nil, err
			}
			ids, err := output(ctx, "docker", "ps", "-a", "-q")
			if err != nil || len(strings.Fields(ids)) == 0 {
				return nil, err
			}
			args := append([]string{"inspect", "--type", "container", "--format",
				`{{.Name}}|{{.HostConfig.LogConfig.Type}}|{{index .HostConfig.LogConfig.Config "max-size"}}|{{.LogPath}}`}, strings.Fields(ids)...)
			out, err := output(ctx, "docker", args...)
			if err != nil {
				return nil, err
			}
			var found []Found
			var unlimited []string
			for _, line := range strings.Split(out, "\n") {
				f := strings.Split(line, "|")
				if len(f) != 4 || f[1] != "json-file" || f[2] != "" {
					continue
				}
				name := strings.TrimPrefix(f[0], "/")
				unlimited = append(unlimited, name)
				if st, err := os.Stat(onServer(f[3])); err == nil && f[3] != "" && st.Size() >= 1<<30 {
					found = append(found, Found{ID: name, Level: levelWarning, Title: "The log of " + name + " is large",
						What: fmt.Sprintf("The log of %s is %s and has no size limit.", name, amount(uint64(st.Size())))})
				}
			}
			if len(unlimited) > 0 {
				found = append(found, Found{What: fmt.Sprintf("%d of the containers have none: %s.", len(unlimited), clip(strings.Join(unlimited, ", "), 200))})
			}
			return found, nil
		},
		Tests: []Case{
			{Name: "no size set", Files: map[string]string{"boot/config/docker.json": `{"enabled":true}`},
				Commands: map[string]string{"docker ps -a -q": "a1\n", inspectLogs + " a1": "/web|json-file||/var/log/a1.log\n"}, Want: "1 of the containers have none: web."},
			{Name: "size set", Files: map[string]string{"boot/config/docker.json": `{"enabled":true}`},
				Commands: map[string]string{"docker ps -a -q": "a1\n", inspectLogs + " a1": "/web|json-file|10m|/var/log/a1.log\n"}},
			{Name: "Docker off", Files: map[string]string{"boot/config/docker.json": `{"enabled":false}`}},
		},
	})
}
