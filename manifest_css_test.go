package main

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestCSSMatchesEachRenderedPage(t *testing.T) {
	const style = "<style>\n{{.Smol.InlineCSS}}\n</style>"
	for _, tc := range []struct {
		name, block  string
		index, about bool
	}{
		{"included", style, true, true},
		{"omitted", "", false, false},
		{"conditional", `{{if eq .Page.Slug "index"}}` + style + "{{end}}", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := testSite(t)
			writeContentSource(t, dir, "page", "about", ".html", []string{"title: About"}, "<p>About</p>")
			theme := filepath.Join(dir, "themes", "default")
			replaceInFile(t, filepath.Join(theme, "partials", "head.html.tmpl"), style, tc.block)
			css := readText(t, filepath.Join(theme, "assets", "style.css"))
			digest := sha256.Sum256([]byte(css))
			buildSite(t, dir)
			for page, want := range map[string]bool{"index.html": tc.index, "about/index.html": tc.about} {
				html := readText(t, filepath.Join(dir, "public", page))
				if strings.Contains(html, css) != want {
					t.Fatalf("%s: expected embedded CSS = %t", page, want)
				}
				resource := resourceWithKind(decodeManifestMap(t, html), "css")
				if (resource != nil) != want {
					t.Errorf("%s: CSS resource = %#v, want present = %t", page, resource, want)
				} else if want && (resource["embedded_as"] != "inline-style" || resource["sha256"] != hex.EncodeToString(digest[:])) {
					t.Errorf("%s: incorrect CSS resource: %#v", page, resource)
				}
			}
		})
	}
}
