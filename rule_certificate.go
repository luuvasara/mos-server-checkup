// The web page's certificate ends soon.
package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"
)

func init() {
	register(Rule{
		ID: "certificate", Level: levelWarning,
		Title: "The web page's certificate ends soon",
		Why:   "After that day the browser warns or refuses, and programs that check it stop connecting.",
		Fix:   "Replace /boot/config/system/ssl/nginx.crt and its key, then run /etc/init.d/nginx restart in a terminal, as the web server works from a copy made when it starts. Or regenerate the certificates in MOS's system settings.",
		Link:  "/mosSettings/system",
		Find: func(_ context.Context) ([]Found, error) {
			conf, err := read("/etc/nginx/nginx.conf")
			if errors.Is(err, fs.ErrNotExist) || err == nil && !strings.Contains(string(conf), "ssl_certificate ") {
				return nil, nil // no HTTPS
			}
			if err != nil {
				return nil, err
			}
			b, err := read("/etc/nginx/ssl/nginx.crt")
			if err != nil {
				return nil, err
			}
			block, _ := pem.Decode(b)
			if block == nil {
				return nil, errors.New("the certificate file holds no certificate")
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, err
			}
			left := cert.NotAfter.Sub(clockNow())
			day := cert.NotAfter.Format("2 January 2006")
			switch {
			case left <= 0:
				return []Found{{Level: levelError, Title: "The web page's certificate has ended", What: "It ended on " + day + "."}}, nil
			case left < 30*24*time.Hour:
				return []Found{{What: fmt.Sprintf("It ends on %s, in %d days.", day, int(left.Hours()/24))}}, nil
			}
			return nil, nil
		},
		Tests: []Case{
			{Name: "no HTTPS", Files: map[string]string{"etc/nginx/nginx.conf": "server { listen 80; }"}},
		},
	})
}
