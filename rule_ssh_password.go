// SSH lets root in with a password and no key is set up.
package main

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
)

// Our plugin that manages SSH keys, and its page in MOS. It is named only where
// it is installed, as that page exists only there.
// As OpenSSH answers for root coming from elsewhere, so that Match blocks count.
const sshdAsRoot = "sshd -T -C user=root,host=192.0.2.1,addr=192.0.2.1,laddr=192.0.2.2,lport=22"

const sshPlugin, sshKeysPage = "ssh-access", "/plugins/ssh-access"

// rootHasKey says whether root may have a key, in the files sshd names. What
// cannot be told counts as a key: keys from a program, or a file on a pool,
// which is not read so that no disk wakes.
func rootHasKey(sshd []string) (bool, error) {
	files := ".ssh/authorized_keys .ssh/authorized_keys2"
	for _, l := range sshd {
		if v, ok := strings.CutPrefix(l, "authorizedkeysfile "); ok {
			files = v
		}
		if v, ok := strings.CutPrefix(l, "authorizedkeyscommand "); ok && v != "none" {
			return true, nil
		}
	}
	for _, file := range strings.Fields(files) {
		if file == "none" {
			continue
		}
		file = strings.NewReplacer("%%", "%", "%h", "/root", "%u", "root", "%U", "0").Replace(file)
		if !filepath.IsAbs(file) {
			file = filepath.Join("/root", file)
		}
		if strings.HasPrefix(filepath.Clean(file), "/mnt/") {
			return true, nil
		}
		keys, err := read(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		for _, k := range strings.Split(string(keys), "\n") {
			if k = strings.TrimSpace(k); k != "" && !strings.HasPrefix(k, "#") {
				return true, nil
			}
		}
	}
	return false, nil
}

func init() {
	register(Rule{
		ID: "ssh_password", Level: levelAdvice,
		Title:  "SSH login works by password only",
		Why:    "A password can be tried again and again from any machine that reaches the server; a key cannot be guessed that way.",
		Fix:    "MOS has no page for SSH keys: add your public key to /root/.ssh/authorized_keys in a terminal (MOS keeps it on the boot stick), check that it logs in, then switch password login off. Or switch SSH off if unused.",
		Link:   "/mosSettings/networkServices",
		Source: "https://infosec.mozilla.org/guidelines/openssh",
		Find: func(ctx context.Context) ([]Found, error) {
			on, err := running("sshd")
			if err != nil || !on {
				return nil, err
			}
			args := strings.Fields(sshdAsRoot)
			out, err := output(ctx, args[0], args[1:]...)
			if err != nil {
				return nil, err
			}
			lines := strings.Split(out, "\n")
			if !slices.Contains(lines, "passwordauthentication yes") || !slices.Contains(lines, "permitrootlogin yes") {
				return nil, nil
			}
			if key, err := rootHasKey(lines); err != nil || key {
				return nil, err
			}
			f := Found{What: "root can log in over SSH with a password, and no key is set up."}
			if _, err := read(pluginsDir + "/" + sshPlugin + "/template.json"); err == nil {
				f.Link = sshKeysPage
				f.Do = "Open SSH Access: add your public key there, check that it logs in, then switch password login off. Or switch SSH off if unused."
			}
			return []Found{f}, nil
		},
		Tests: []Case{
			{Name: "password, no key", Files: map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{sshdAsRoot: "permitrootlogin yes\npasswordauthentication yes\n"}, Want: "no key is set up"},
			{Name: "a key", Files: map[string]string{"root/.ssh/authorized_keys": "ssh-ed25519 AAAA example\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{sshdAsRoot: "permitrootlogin yes\npasswordauthentication yes\n"}},
			{Name: "a key in the second file", Files: map[string]string{"root/.ssh/authorized_keys2": "ssh-ed25519 AAAA example\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{sshdAsRoot: "permitrootlogin yes\npasswordauthentication yes\nauthorizedkeysfile .ssh/authorized_keys .ssh/authorized_keys2\n"}},
			{Name: "keys kept elsewhere", Files: map[string]string{"etc/ssh/keys/root": "ssh-ed25519 AAAA example\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{sshdAsRoot: "permitrootlogin yes\npasswordauthentication yes\nauthorizedkeysfile /etc/ssh/keys/%u\n"}},
			{Name: "keys kept elsewhere, none there", Files: map[string]string{"root/.ssh/authorized_keys": "ssh-ed25519 AAAA example\n", "proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{sshdAsRoot: "permitrootlogin yes\npasswordauthentication yes\nauthorizedkeysfile %h/other\n"}, Want: "no key is set up"},
			{Name: "keys from a program", Files: map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{sshdAsRoot: "permitrootlogin yes\npasswordauthentication yes\nauthorizedkeyscommand /usr/bin/keys\n"}},
			{Name: "password login off", Files: map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": "", "proc/8/comm": "sshd", "proc/8/ns/mnt": ""},
				Commands: map[string]string{sshdAsRoot: "permitrootlogin yes\npasswordauthentication no\n"}},
			{Name: "SSH off", Files: map[string]string{"proc/1/comm": "init", "proc/1/ns/mnt": ""}},
		},
	})
}
