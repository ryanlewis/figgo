#!/usr/bin/env bash
# Checks that Go can pack the last commit as a module. If it cannot, for example
# because of a file name it does not allow, `go install` and `go get` of figgo
# fail for everyone. Go does the check itself: it downloads the module, with
# this clone in the place of GitHub.
set -euo pipefail

module=github.com/ryanlewis/figgo
clone=$(git rev-parse --show-toplevel)
commit=$(git rev-parse HEAD)
cache=$(mktemp -d)
trap 'rm -rf "$cache"' EXIT

export GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0="url.file://$clone.insteadOf"
export GIT_CONFIG_VALUE_0="https://$module"

GOPRIVATE=$module GOTOOLCHAIN=local GOMODCACHE=$cache GOFLAGS=-modcacherw \
    go mod download "$module@$commit"
echo "Go can pack $module"
