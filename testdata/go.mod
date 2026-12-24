// This file makes testdata a module of its own, so that Go leaves it out of the
// figgo module. Do not delete it: some goldens have an apostrophe in their
// path, which Go does not allow in a module, and with them in it, `go install`
// and `go get` of figgo fail for everyone.
module github.com/ryanlewis/figgo/testdata
