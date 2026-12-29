// SSH lets root in with a password and no key is set up.
package main

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
)

// sshKeysPage is the page of a plugin that manages SSH keys. Empty until there is
// a published one to name; the fix then names it too.
const sshKeysPage = ""

func init() {
	register(Rule{
		ID: "ssh_password", Level: levelAdvice,
		Title:  "SSH login works by password only",
		Why:    "A password can be tried again and again from any machine that reaches the server; a key cannot be guessed that way.",
		Fix:    "MOS has no page for SSH keys: add your public key to /root/.ssh/authorized_keys in a terminal (MOS keeps it on the boot stick), check that it logs in, then switch password login off. Or switch SSH off if unused.",
		Link:   cmp.Or(sshKeysPage, "/mosSettings/networkServices"),
		Source: "https://infosec.mozilla.org/guidelines/openssh",
		Find: func(ctx context.Context) ([]Found, error) {
			on, err := running("sshd")
			if err != nil || !on {
				return nil, err
			}
			out, err := output(ctx, "sshd", "-T")
			if err != nil {
				return nil, err
			}
			lines := strings.Split(out, "\n")
			if !slices.Contains(lines, "passwordauthentication yes") || !slices.Contains(lines, "permitrootlogin yes") {
				return nil, nil
			}
			keys, err := read("/root/.ssh/authorized_keys")
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			for _, k := range strings.Split(string(keys), "\n") {
				if k = strings.TrimSpace(k); k != "" && !strings.HasPrefix(k, "#") {
					return nil, nil
				}
			}
			return []Found{{What: "root can log in over SSH with a password, and no key is set up."}}, nil
		},
		Tests: []Case{
			{Name: "password, no key", Files: map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{"sshd -T": "permitrootlogin yes\npasswordauthentication yes\n"}, Want: "no key is set up"},
			{Name: "a key", Files: map[string]string{"root/.ssh/authorized_keys": "ssh-ed25519 AAAA example\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{"sshd -T": "permitrootlogin yes\npasswordauthentication yes\n"}},
			{Name: "password login off", Files: map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{"sshd -T": "permitrootlogin yes\npasswordauthentication no\n"}},
			{Name: "SSH off", Files: map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": ""}},
		},
	})
}
