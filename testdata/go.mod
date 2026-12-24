// This file makes testdata a module of its own, so that Go leaves it out of the
// figgo module. Do not delete it: some goldens have names that Go does not
// allow in a module (an apostrophe, or names that differ only in case), and
// with them in it, `go install` and `go get` of figgo fail for everyone.
module github.com/ryanlewis/figgo/testdata
