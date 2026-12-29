package docs

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:generate go run ../../cmd/build-docs-index/redirects

//go:embed assets/redirects.json
var redirectData []byte

var docRedirects map[string]string

func init() {
	if err := json.Unmarshal(redirectData, &docRedirects); err != nil {
		panic(err)
	}
}

func redirectedDocURL(canonical string) string {
	if strings.HasSuffix(canonical, ".md") {
		canonical = alternateDocURL(canonical)
	}
	return docRedirects[canonical]
}
