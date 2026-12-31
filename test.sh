#!/bin/sh
# Runs the checks and tests in a container:  ./test.sh
# BUILD_HOST=user@host runs it there over SSH; BUILD_WRAP goes before docker, ex. "flock -w 3600 /tmp/build.lock".
set -eu
cd "$(dirname "$0")"
image=golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e
cmd="docker run --rm -i --memory=1500m --memory-swap=1500m $image sh -euc 'mkdir /w; cd /w; tar x
	apt-get update -qq >&2; apt-get install -qq -y --no-install-recommends jq shellcheck >&2
	unformatted=\$(gofmt -l .); gofmt -d . >&2 || :
	go vet ./...
	GOARCH=arm64 go vet ./...
	shellcheck -S warning functions build.sh test.sh
	for f in maintainer.json plugins/*.json; do jq -e . \$f >/dev/null; done
	go test -p 2 -count=1 ./...
	test -z \"\$unformatted\" || { echo not gofmt-ed: \$unformatted; exit 1; }'"
on() { # a command, here or on the build host
	if [ -n "${BUILD_HOST:-}" ]; then ssh "$BUILD_HOST" "${BUILD_WRAP:-} $1"; else sh -c "${BUILD_WRAP:-} $1"; fi
}

# no settings.json in the repository: the defaults are in the program, and a file here could replace saved settings
root=
[ ! -f settings.json ] || root=settings.json
tar -c go.mod page/plugin.config.js page/vite.config.js $root ./*.go functions maintainer.json plugins build.sh test.sh page/src/Plugin.vue | on "$cmd"

# The page's own logic.
node=node:22-bookworm-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e
tar -c build.sh plugins page/package.json page/plugin.config.js page/src page/test |
	on "docker run --rm -i --memory=1500m --memory-swap=1500m $node sh -euc 'mkdir /w; cd /w; tar x; node --test page/test/*.test.js'"
