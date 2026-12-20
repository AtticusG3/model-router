package config

import (
	"regexp"
	"strings"
)

// CompileGlob turns a model-id glob into a regexp. "*" matches any run of
// characters, slashes included (model ids look like "vendor/model"), "?" one
// character, and everything else matches itself.
func CompileGlob(g string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for _, c := range g {
		switch c {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// GlobMatch reports whether id matches glob g (see CompileGlob). A glob that
// does not compile matches nothing.
func GlobMatch(g, id string) bool {
	re, err := CompileGlob(g)
	return err == nil && re.MatchString(id)
}
