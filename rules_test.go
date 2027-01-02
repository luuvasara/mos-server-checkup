package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runCase builds the made-up server of one case and asks the rule.
func runCase(t *testing.T, r Rule, c Case) ([]Found, error) {
	t.Helper()
	root := t.TempDir()
	for path, content := range c.Files {
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		if strings.HasSuffix(path, "/ns/mnt") {
			err = os.Symlink("mnt:[1]", p)
		} else {
			err = os.WriteFile(p, []byte(content), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	oldRun, oldRoot, oldProc, oldDocker, oldSync, oldPlugin := run, sysRoot, procDir, dockerConf, synchronised, pluginDir
	defer func() {
		run, sysRoot, procDir, dockerConf, synchronised, pluginDir = oldRun, oldRoot, oldProc, oldDocker, oldSync, oldPlugin
	}()
	pluginDir = filepath.Join(root, "boot/optional/plugins/server-checkup")
	sysRoot, procDir, dockerConf = root, filepath.Join(root, "proc"), filepath.Join(root, "boot/config/docker.json")
	synchronised = func() (bool, error) { return !c.Unsynced, nil }
	run = func(_ context.Context, name string, args ...string) ([]byte, int, error) {
		out, ok := c.Commands[strings.Join(append([]string{name}, args...), " ")]
		if !ok {
			for line := range c.Commands {
				if strings.HasPrefix(line, name+" ") {
					t.Errorf("%s: asked something the case does not know: %s %v", c.Name, name, args)
				}
			}
			return nil, -1, fs.ErrNotExist
		}
		return []byte(out), 0, nil
	}
	found, err := r.Find(context.Background())
	var stands absent
	if errors.As(err, &stands) {
		err = nil
	}
	return found, err
}

// Every rule says what it must, and every case holds: at least one that finds
// and one that does not, so a rule that always or never speaks fails.
func TestRules(t *testing.T) {
	if len(rules) < 10 {
		t.Fatalf("%d rules", len(rules))
	}
	seen := map[string]bool{}
	for _, r := range rules {
		if r.ID == "" || r.Title == "" || r.Why == "" || r.Fix == "" || r.Link == "" || r.Find == nil || seen[r.ID] {
			t.Errorf("%q: incomplete or twice", r.ID)
		}
		seen[r.ID] = true
		if r.Level != levelAdvice && r.Level != levelWarning && r.Level != levelError {
			t.Errorf("%s: level %q", r.ID, r.Level)
		}
		if r.Level == levelAdvice && !strings.HasPrefix(r.Source, "https://") {
			t.Errorf("%s: advice needs its source", r.ID)
		}
		found, clean := 0, 0
		for _, c := range r.Tests {
			got, err := runCase(t, r, c)
			if err != nil {
				t.Errorf("%s, %s: %v", r.ID, c.Name, err)
				continue
			}
			text := ""
			for _, f := range got {
				text += f.What + "\n"
			}
			switch {
			case c.Want == "" && len(got) != 0:
				t.Errorf("%s, %s: found %q", r.ID, c.Name, text)
			case c.Want != "" && !strings.Contains(text, c.Want):
				t.Errorf("%s, %s: got %q, want %q", r.ID, c.Name, text, c.Want)
			}
			if c.Want == "" {
				clean++
			} else {
				found++
			}
		}
		if r.ID != "certificate" && (found == 0 || clean == 0) {
			t.Errorf("%s: needs a case that finds and one that does not", r.ID)
		}
	}
}

// The certificate is made here, so that it does not age in the source.
func TestCertificate(t *testing.T) {
	var rule Rule
	for _, r := range rules {
		if r.ID == "certificate" {
			rule = r
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		days        int
		level, want string
	}{{90, "", ""}, {10, levelWarning, "in 9 days"}, {-1, levelError, "It ended on"}} {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "nas.example"},
			NotBefore: time.Now().Add(-1000 * time.Hour), NotAfter: time.Now().Add(time.Duration(c.days) * 24 * time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		got, err := runCase(t, rule, Case{Files: map[string]string{
			"etc/nginx/nginx.conf":    "    ssl_certificate         /etc/nginx/ssl/nginx.crt;\n",
			"etc/nginx/ssl/nginx.crt": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		}})
		if err != nil {
			t.Fatal(err)
		}
		if c.want == "" {
			if len(got) != 0 {
				t.Errorf("%d days: %v", c.days, got)
			}
			continue
		}
		level := rule.Level
		if len(got) == 1 && got[0].Level != "" {
			level = got[0].Level
		}
		if len(got) != 1 || level != c.level || !strings.Contains(got[0].What, c.want) {
			t.Errorf("%d days: %+v", c.days, got)
		}
	}
}

// Advice stays on the page, a warning is sent, an ignored finding is listed.
func TestLevels(t *testing.T) {
	b := newBox(t)
	s := newState()
	sent := func(set Settings, items ...Item) []string {
		b.sent = nil
		if err := s.apply(set, map[string]Result{"r": {Items: items, Absent: func(string) Outcome { return Well }}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		return b.sent
	}
	advice := Item{Key: "r:a", Title: "An advice", Level: levelAdvice}
	if got := sent(DefaultSettings(), advice); len(got) != 0 || len(s.Items) != 1 {
		t.Errorf("advice: sent %v, kept %v", got, s.Items)
	}
	if got := sent(DefaultSettings()); len(got) != 0 || len(s.Items) != 0 {
		t.Errorf("advice that ended: sent %v, kept %v", got, s.Items)
	}
	warning := Item{Key: "r:w", Title: "A warning", Level: levelWarning}
	if got := sent(DefaultSettings(), warning); len(got) != 1 {
		t.Errorf("warning: sent %v", got)
	}
	set := DefaultSettings()
	set.Ignore = []string{"r:a"}
	sent(set, advice)
	if s.Ignored["r:a"] != "An advice" || s.Items["r:a"] != nil {
		t.Errorf("ignored: %v %v", s.Ignored, s.Items)
	}
}

// What lies on a mounted pool is not looked at further: that could wake a disk.
func TestNotThereStopsAtAMount(t *testing.T) {
	was, box := deviceOf, sysRoot
	defer func() { deviceOf, sysRoot = was, box }()
	sysRoot = ""
	devices := map[string]uint64{"/": 1, "/boot": 2, "/mnt": 1, "/mnt/tank": 3}
	deviceOf = func(path string) (uint64, error) {
		if d, ok := devices[path]; ok {
			return d, nil
		}
		return 0, fs.ErrNotExist
	}
	if notThere("/mnt/tank/gone.sh") {
		t.Fatal("looked into a pool")
	}
	delete(devices, "/mnt/tank") // control: not mounted
	if !notThere("/mnt/tank/gone.sh") {
		t.Fatal("a pool that is not mounted is not seen")
	}
}
