package main

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckPathAcceptsGeneratedOutputs(t *testing.T) {
	t.Run("nested HTML", func(t *testing.T) {
		dir := testSite(t)
		buildSite(t, dir)
		var out strings.Builder
		if err := CheckPath(CheckOptions{Path: dir + "/public", Stdout: &out}); err != nil {
			t.Fatalf("CheckPath nested HTML: %v", err)
		}
		if !strings.Contains(out.String(), "ok: ") {
			t.Fatalf("CheckPath did not report checked files: %q", out.String())
		}
	})
	t.Run("flat XHTML", func(t *testing.T) {
		dir := t.TempDir()
		if err := InitSiteWithStarter(dir, starterClassicXHTML); err != nil {
			t.Fatalf("InitSiteWithStarter classic-xhtml: %v", err)
		}
		buildSite(t, dir)
		if err := CheckPath(CheckOptions{Path: dir + "/public", Mode: outputModeXHTML5}); err != nil {
			t.Fatalf("CheckPath flat XHTML: %v", err)
		}
	})
	t.Run("Gemini", func(t *testing.T) {
		dir := geminiSite(t, "")
		writeGeminiPage(t, dir, "index", "Home", "Welcome.\n")
		if err := BuildSite(BuildOptions{SiteDir: dir}); err != nil {
			t.Fatalf("BuildSite Gemini: %v", err)
		}
		if err := CheckPath(CheckOptions{Path: dir + "/public", Mode: outputModeFlatGemini}); err != nil {
			t.Fatalf("CheckPath Gemini: %v", err)
		}
	})
}

func TestCheckHTMLSinglePolicy(t *testing.T) {
	for _, html := range []string{`<input type="checkbox" id="cb12" />`, `<svg xmlns="http://www.w3.org/2000/svg" role="img" viewBox="0 0 1 1"><title>Clean</title><path d="M0 0h1v1z"/></svg>`} {
		if err := CheckHTML(html); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckHTMLRejectsUnsafeContent(t *testing.T) {
	tests := map[string]struct {
		html string
		want string
	}{
		"script":              {html: `<script>alert(1)</script>`, want: "JavaScript"},
		"event handler":       {html: `<p onclick="alert(1)">Bad</p>`, want: "event handler"},
		"external resource":   {html: `<link rel="stylesheet" href="https://example.org/x.css">`, want: "external resources"},
		"non embedded image":  {html: `<img src="x.png" alt="x">`, want: "non-embedded"},
		"unsafe inline style": {html: `<style>@import "x.css";</style><p>Bad</p>`, want: "inline style"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := CheckHTML(tc.html)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckHTML error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCheckHTMLRejectsUnsafeStyleVariants(t *testing.T) {
	tests := map[string]struct {
		html string
		want string
	}{
		"closed":            {html: `<style>@import "x.css";</style>`, want: "inline style"},
		"whitespace closed": {html: "<style>@import \"x.css\";</style \t>", want: "inline style"},
		"newline closed":    {html: "<style>@import \"x.css\";</style\n>", want: "inline style"},
		"uppercase":         {html: `<STYLE>@import "x.css";</STYLE>`, want: "unsupported static element"},
		"attributes":        {html: `<style type="text/css">@import "x.css";</style>`, want: "inline style"},
		"unclosed":          {html: `<style>@import "x.css";`, want: "well-formed XML"},
		"multi block":       {html: `<style>p { color: black; }</style><p>Ok.</p><style>body { background: url(x.png); }</style>`, want: "inline style"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := CheckHTML(tc.html)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckHTML error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCheckHTMLValidatesManifestWhenPresent(t *testing.T) {
	validManifest := manifestFixture(t, `"smol-attested-manifest-v1"`, `"`+Profile+`"`)
	if _, ok, err := ExtractManifest(`<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + validManifest); err != nil || !ok {
		t.Fatalf("ExtractManifest valid = %v, %v", ok, err)
	}
	tests := map[string]struct {
		html string
		want string
	}{
		"malformed base64": {
			html: `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestCommentStart + "not-base64!" + manifestCommentEnd,
			want: "invalid manifest base64",
		},
		"invalid JSON": {
			html: `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestCommentStart + base64.StdEncoding.EncodeToString([]byte("{")) + manifestCommentEnd,
			want: "invalid manifest JSON",
		},
		"wrong format": {
			html: `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestFixture(t, `"wrong-format"`, `"`+Profile+`"`),
			want: "format",
		},
		"wrong profile": {
			html: `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestFixture(t, `"smol-attested-manifest-v1"`, `"wrong/profile"`),
			want: "profile",
		},
		"crlf wrong profile": {
			html: strings.ReplaceAll(`<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>`+manifestFixture(t, `"smol-attested-manifest-v1"`, `"wrong/profile"`), "\n", "\r\n"),
			want: "profile",
		},
		"javascript policy true": {
			html: `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestFixtureWithPolicy(t, false, `"smol-attested-manifest-v1"`, `"`+Profile+`"`, true, false, true),
			want: "policy.javascript",
		},
		"external resources policy true": {
			html: `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestFixtureWithPolicy(t, false, `"smol-attested-manifest-v1"`, `"`+Profile+`"`, false, true, true),
			want: "policy.external_resources",
		},
		"self contained policy false": {
			html: `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestFixtureWithPolicy(t, false, `"smol-attested-manifest-v1"`, `"`+Profile+`"`, false, false, false),
			want: "policy.self_contained",
		},
		"duplicate region": {
			html: authoredContentOpen + "Ok." + authoredContentClose + manifestFixtureWithRegions(t, `[{"name":"authored-content","sha256":"`+strings.Repeat("a", 64)+`"},{"name":"authored-content","sha256":"`+strings.Repeat("b", 64)+`"}]`),
			want: "duplicate region",
		},
		"duplicate unknown region": {
			html: `<p>ok</p>` + manifestFixtureWithRegions(t, `[{"name":"future-region","sha256":"`+strings.Repeat("a", 64)+`"},{"name":"future-region","sha256":"`+strings.Repeat("b", 64)+`"}]`),
			want: "duplicate region",
		},
		"malformed region hash": {
			html: authoredContentOpen + "Ok." + authoredContentClose + manifestFixtureWithRegions(t, `[{"name":"authored-content","sha256":"`+strings.Repeat("A", 64)+`"}]`),
			want: "lowercase hex SHA-256",
		},
		"malformed resource hash": {
			html: `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestFixtureWithResources(t, `[{"kind":"inline-style","source":"theme:assets/style.css","embedded_as":"style","sha256":"`+strings.Repeat("A", 64)+`"}]`),
			want: "resources[0].sha256 must be lowercase hex SHA-256",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := CheckHTML(tc.html)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckHTML error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCheckHTMLVerifiesManifestRegionHashes(t *testing.T) {
	html := authoredContentOpen + "Alpha." + authoredContentClose
	hashes, err := regionHashes(html)
	if err != nil {
		t.Fatalf("regionHashes: %v", err)
	}
	comment := manifestFixtureWithRegions(t, `[{"name":"authored-content","sha256":"`+hashes[regionAuthoredContent]+`"}]`)
	if err := CheckHTML(html + comment); err != nil {
		t.Fatalf("CheckHTML valid region hash: %v", err)
	}
	if err := CheckHTML(`<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestFixtureWithRegions(t, `[{"name":"future-region","sha256":"`+strings.Repeat("a", 64)+`"}]`)); err != nil {
		t.Fatalf("CheckHTML should accept unknown future region without known markers: %v", err)
	}
	if err := CheckHTML(`<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>` + manifestFixtureWithRegions(t, `[{"name":"future-region","sha256":"future-digest"}]`)); err != nil {
		t.Fatalf("CheckHTML should accept non-hex unknown future region digest: %v", err)
	}
	noRegions := html + manifestFixture(t, `"smol-attested-manifest-v1"`, `"`+Profile+`"`)
	if err := CheckHTML(noRegions); err != nil {
		t.Fatalf("CheckHTML should ignore undeclared marker-looking comments: %v", err)
	}
	unknownOnly := html + manifestFixtureWithRegions(t, `[{"name":"future-region","sha256":"`+strings.Repeat("a", 64)+`"}]`)
	if err := CheckHTML(unknownOnly); err != nil {
		t.Fatalf("CheckHTML should ignore undeclared known marker when only unknown region is declared: %v", err)
	}
	tampered := strings.Replace(html, "Alpha", "Alphi", 1) + comment
	if err := CheckHTML(tampered); err == nil || !strings.Contains(err.Error(), `region "authored-content" hash mismatch`) || !strings.Contains(err.Error(), "line-ending-sensitive") {
		t.Fatalf("CheckHTML tampered region error = %v, want byte-exact hash mismatch", err)
	}
	missingMarker := strings.Replace(html, authoredContentOpen, `<!--not-smol:authored-content-->`, 1) + comment
	if err := CheckHTML(missingMarker); err == nil || !strings.Contains(err.Error(), `declared in manifest but not found`) {
		t.Fatalf("CheckHTML missing marked region error = %v, want missing region", err)
	}
	emptyRegions := html + manifestFixtureWithRegions(t, `[]`)
	if err := CheckHTML(emptyRegions); err != nil {
		t.Fatalf("CheckHTML should ignore marker when regions is empty: %v", err)
	}
}

func TestCheckHTMLDeclaredRegionRequiresCleanMarkerPair(t *testing.T) {
	validHash := sha256Hex("Alpha.")
	tests := map[string]struct {
		html string
		want string
	}{
		"missing open": {
			html: "Alpha." + manifestFixtureWithRegions(t, `[{"name":"authored-content","sha256":"`+validHash+`"}]`),
			want: `declared in manifest but not found`,
		},
		"duplicate open": {
			html: authoredContentOpen + "Alpha." + authoredContentClose + authoredContentOpen + "Beta." + authoredContentClose + manifestFixtureWithRegions(t, `[{"name":"authored-content","sha256":"`+validHash+`"}]`),
			want: `open marker appears 2 times`,
		},
		"missing close": {
			html: authoredContentOpen + "Alpha." + manifestFixtureWithRegions(t, `[{"name":"authored-content","sha256":"`+validHash+`"}]`),
			want: `missing exact close marker`,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := CheckHTML(tc.html)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckHTML error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCheckHTMLAllowsAttestTrailer(t *testing.T) {
	html := authoredContentOpen + "Alpha." + authoredContentClose
	hashes, err := regionHashes(html)
	if err != nil {
		t.Fatalf("regionHashes: %v", err)
	}
	comment := manifestFixtureWithRegions(t, `[{"name":"authored-content","sha256":"`+hashes[regionAuthoredContent]+`"}]`)
	trailer := "\n<!--ATTESTEDHTML EVIDENCE V1\nplaceholder\nATTESTEDHTML EVIDENCE END-->"
	if err := CheckHTML(html + comment + trailer); err != nil {
		t.Fatalf("CheckHTML rejected attest trailer: %v", err)
	}
}

func TestCheckHTMLRegionHashesAreLineEndingSensitive(t *testing.T) {
	dir := testSite(t)
	buildSite(t, dir)
	html := readText(t, dir+"/public/index.html")
	crlf := strings.ReplaceAll(html, "\n", "\r\n")
	err := CheckHTML(crlf)
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") || !strings.Contains(err.Error(), "line-ending-sensitive") {
		t.Fatalf("CheckHTML CRLF-converted page error = %v, want line-ending-sensitive hash mismatch", err)
	}
}

func TestManifestCommentNilResourcesEmitsEmptyArray(t *testing.T) {
	comment, err := ManifestComment(SiteView{
		Title:           "Site",
		BaseURL:         "https://example.org",
		CanonicalOrigin: "https://example.org",
		Publisher:       "Publisher",
	}, Page{
		Kind:         "page",
		Title:        "Page",
		CanonicalURL: "https://example.org/page",
	}, nil, nil)
	if err != nil {
		t.Fatalf("ManifestComment nil resources: %v", err)
	}
	manifest := decodeManifestMap(t, comment)
	resources, ok := manifest["resources"].([]any)
	if !ok || len(resources) != 0 {
		t.Fatalf("resources = %#v, want empty array", manifest["resources"])
	}
}

func TestDecodeManifestMapPreservesExtraFields(t *testing.T) {
	comment := manifestFixtureWithPolicy(t, true, `"smol-attested-manifest-v1"`, `"`+Profile+`"`, false, false, true)
	manifest := decodeManifestMap(t, comment)
	if manifest["extra_field"] != "preserved" {
		t.Fatalf("extra_field = %#v, want preserved", manifest["extra_field"])
	}
}

func TestCheckPathSelectedDirectory(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "build")
	writeText(t, filepath.Join(root, "index.html"), xhtmlDocument("", "<p>Home</p>"))
	writeText(t, filepath.Join(root, "sub", "second.html"), xhtmlDocument("", "<p>Two</p>"))
	outside := filepath.Join(dir, "outside")
	writeText(t, filepath.Join(outside, "invalid.html"), "<script>ignored</script>")
	current := filepath.Join(dir, "current")
	missing := filepath.Join(dir, "missing")
	for link, target := range map[string]string{
		current: root, missing: filepath.Join(dir, "absent"), filepath.Join(root, "extra"): outside,
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	for _, selected := range []string{root, current, missing} {
		var first string
		for _, suffix := range []string{"", string(os.PathSeparator)} {
			path := selected + suffix
			var out strings.Builder
			err := CheckPath(CheckOptions{Path: path, Stdout: &out})
			if selected == missing {
				if !errors.Is(err, os.ErrNotExist) || out.Len() != 0 {
					t.Errorf("CheckPath(%q) = %v, %q, want missing target", path, err, out.String())
				}
				continue
			}
			got := out.String()
			if err != nil || strings.Count(got, "ok: ") != 2 || !strings.Contains(got, "/index.html") || !strings.Contains(got, "/sub/second.html") {
				t.Errorf("CheckPath(%q) = %v, %q, want only two local pages", path, err, got)
			}
			if suffix == "" {
				first = got
			} else if got != first {
				t.Errorf("trailing separator changed results for %q: %q vs %q", selected, got, first)
			}
		}
	}
}

func TestCheckPathWalksDirectoriesAndAggregatesFailures(t *testing.T) {
	dir := t.TempDir()
	writeText(t, dir+"/ok.html", `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>`)
	writeText(t, dir+"/notes.txt", "<script>ignored</script>")
	writeText(t, dir+"/nested/bad.html", "<script>alert(1)</script>")
	var out strings.Builder
	err := CheckPath(CheckOptions{Path: dir, Stdout: &out})
	if err == nil || !strings.Contains(err.Error(), "1 file(s) failed") {
		t.Fatalf("CheckPath error = %v, want aggregate failure", err)
	}
	got := out.String()
	if !strings.Contains(got, "ok: ") || !strings.Contains(got, "fail: ") || strings.Contains(got, "notes.txt") {
		t.Fatalf("CheckPath output = %q", got)
	}
}

func TestCheckPathRejectsUnsupportedFileAndModeMix(t *testing.T) {
	dir := t.TempDir()
	writeText(t, dir+"/notes.txt", "ignored")
	if err := CheckPath(CheckOptions{Path: dir + "/notes.txt"}); err == nil || !strings.Contains(err.Error(), "unsupported file extension") {
		t.Fatalf("CheckPath unsupported file error = %v", err)
	}
	writeText(t, dir+"/index.html", `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>`)
	err := CheckPath(CheckOptions{Path: dir, Mode: outputModeFlatGemini})
	if err == nil || !strings.Contains(err.Error(), "failed check") {
		t.Fatalf("CheckPath flat Gemini mixed directory error = %v, want failed check", err)
	}
}

func TestRunCheckCLIUsageAndExitCodes(t *testing.T) {
	dir := t.TempDir()
	writeText(t, dir+"/ok.html", `<!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml"><head><meta charset="utf-8" /><title>Test</title></head><body><p>ok</p></body></html>`)
	writeText(t, dir+"/bad.html", "<script>alert(1)</script>")
	writeText(t, dir+"/notes.txt", "not checked")
	tests := map[string]struct {
		args []string
		want int
	}{
		"missing path":          {args: []string{"check"}, want: 2},
		"too many paths":        {args: []string{"check", dir + "/ok.html", dir + "/bad.html"}, want: 2},
		"unknown mode":          {args: []string{"check", "--mode", "loose", dir + "/ok.html"}, want: 2},
		"unsupported extension": {args: []string{"check", dir + "/notes.txt"}, want: 1},
		"valid file":            {args: []string{"check", dir + "/ok.html"}, want: 0},
		"invalid file":          {args: []string{"check", dir + "/bad.html"}, want: 1},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := Run(tc.args, &stdout, &stderr); got != tc.want {
				t.Fatalf("Run(%v) = %d, want %d; stdout=%q stderr=%q", tc.args, got, tc.want, stdout.String(), stderr.String())
			}
		})
	}
}

func manifestFixture(t *testing.T, format, profile string) string {
	return manifestFixtureWithPolicy(t, false, format, profile, false, false, true)
}

func manifestFixtureWithPolicy(t *testing.T, extra bool, format, profile string, javascript, externalResources, selfContained bool) string {
	return manifestFixtureWithPolicyAndRegions(t, extra, format, profile, javascript, externalResources, selfContained, "")
}

func manifestFixtureWithRegions(t *testing.T, regions string) string {
	return manifestFixtureWithPolicyAndRegions(t, false, `"smol-attested-manifest-v1"`, `"`+Profile+`"`, false, false, true, regions)
}

func manifestFixtureWithResources(t *testing.T, resources string) string {
	t.Helper()
	json := `{"format":"smol-attested-manifest-v1","profile":"` + Profile + `","generator":{"name":"tool","version":"0"},"publisher":{"name":"Publisher","origin":"https://example.org","url":"https://example.org"},"page":{"kind":"page","title":"Page","canonical_url":"https://example.org/page","published_utc":"","updated_utc":""},"policy":{"javascript":false,"external_resources":false,"self_contained":true},"allowed_origins":["https://example.org"],"resources":` + resources + `}`
	return manifestCommentStart + base64.StdEncoding.EncodeToString([]byte(json)) + manifestCommentEnd
}

func manifestFixtureWithPolicyAndRegions(t *testing.T, extra bool, format, profile string, javascript, externalResources, selfContained bool, regions string) string {
	t.Helper()
	extraField := ""
	if extra {
		extraField = `,"extra_field":"preserved"`
	}
	regionField := ""
	if regions != "" {
		regionField = `,"regions":` + regions
	}
	json := `{"format":` + format + `,"profile":` + profile + `,"generator":{"name":"tool","version":"0"},"publisher":{"name":"Publisher","origin":"https://example.org","url":"https://example.org"},"page":{"kind":"page","title":"Page","canonical_url":"https://example.org/page","published_utc":"","updated_utc":""},"policy":{"javascript":` + boolJSON(javascript) + `,"external_resources":` + boolJSON(externalResources) + `,"self_contained":` + boolJSON(selfContained) + `},"allowed_origins":["https://example.org"],"resources":[]` + extraField + regionField + `}`
	return manifestCommentStart + base64.StdEncoding.EncodeToString([]byte(json)) + manifestCommentEnd
}

func boolJSON(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
