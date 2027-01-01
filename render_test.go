package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildIdentifiesFailingPage(t *testing.T) {
	for _, tc := range []struct {
		name, body, template, want string
		fields                     []string
	}{
		{name: "body", body: "<form></form>", want: "interactive HTML is not supported"},
		{name: "region", body: "{{.Smol.GeneratedNavigationOpen}}", want: "rendered body contains reserved region marker"},
		{name: "document", body: `<p id="repeat">One</p><p id="repeat">Two</p>`, want: "HTML id must be unique"},
		{name: "template output", template: "<button>Click</button>", want: "interactive HTML is not supported"},
		{name: "template execution", template: "{{.Page.NoSuchField}}", want: "can't evaluate field NoSuchField"},
		{name: "front matter", fields: []string{"toc: true"}, want: "toc requires a markdown body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := testSite(t)
			for _, slug := range []string{"alpha", "beta"} {
				writeContentSource(t, dir, "page", slug, ".html", nil, "<p>Valid</p>")
			}
			path := writeContentSource(t, dir, "page", "problem", ".html", tc.fields, tc.body)
			if tc.template != "" {
				template := filepath.Join(dir, "themes", "default", "templates", "page.html.tmpl")
				replaceInFile(t, template, "{{.Page.ContentHTML}}", `{{if eq .Page.Slug "problem"}}`+tc.template+`{{end}}{{.Page.ContentHTML}}`)
			}
			prefix := `page "problem"`
			if tc.fields != nil {
				prefix = path
			}
			err := BuildSite(BuildOptions{SiteDir: dir})
			if err == nil || strings.Count(err.Error(), prefix) != 1 || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("BuildSite error = %v, want %q once and %q", err, prefix, tc.want)
			}
		})
	}
}

func TestBodyHTMLRendersWithImage(t *testing.T) {
	dir := testSite(t)
	postDir := filepath.Join(dir, "content", "posts", "hello-world")
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	writeBytes(t, filepath.Join(postDir, "assets", "hero.png"), imageBytes)
	writeContentBundleSource(t, dir, "post", "hello-world", ".html", []string{"title: Hello World"}, `{{image "assets/hero.png" "Hero image"}}`)

	siteCfg, err := LoadSiteConfig(dir)
	if err != nil {
		t.Fatalf("LoadSiteConfig: %v", err)
	}
	site, err := siteView(siteCfg)
	if err != nil {
		t.Fatalf("siteView: %v", err)
	}
	_, posts, err := LoadContent(dir, siteCfg)
	if err != nil {
		t.Fatalf("LoadContent: %v", err)
	}
	body, resources, _, err := renderPageBody(posts[0], site, siteCfg.Nav)
	if err != nil {
		t.Fatalf("renderPageBody: %v", err)
	}
	if !strings.Contains(body, `src="data:image/png;base64,`) {
		t.Fatalf("body did not contain embedded png: %s", body)
	}
	if !strings.Contains(body, `alt="Hero image"`) {
		t.Fatalf("body did not contain alt text: %s", body)
	}
	if len(resources) != 1 || resources[0].Kind != "image" {
		t.Fatalf("image resource not recorded: %#v", resources)
	}
}

func TestMarkdownBodyEmbedsImageAndRecordsManifest(t *testing.T) {
	dir := testSite(t)
	pageDir := filepath.Join(dir, "content", "pages", "index")
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	writeBytes(t, filepath.Join(pageDir, "assets", "hero.png"), imageBytes)
	writeMarkdownIndexBundle(t, dir, `![Hero image](assets/hero.png "Hero title")`)
	buildSite(t, dir)
	html := readText(t, filepath.Join(dir, "public", "index.html"))
	if !strings.Contains(html, `src="data:image/png;base64,`) || strings.Contains(html, `src="assets/hero.png"`) {
		t.Fatalf("markdown image was not embedded only as a data URL:\n%s", html)
	}
	if !strings.Contains(html, `alt="Hero image"`) || !strings.Contains(html, `title="Hero title"`) {
		t.Fatalf("markdown image missing alt/title:\n%s", html)
	}
	manifest := decodeManifestMap(t, html)
	imageResource := resourceWithKind(manifest, "image")
	if imageResource == nil {
		t.Fatalf("manifest missing image resource: %#v", manifest["resources"])
	}
	imageHash := sha256.Sum256(imageBytes)
	if imageResource["sha256"] != hex.EncodeToString(imageHash[:]) {
		t.Fatalf("image sha256 = %v, want %s", imageResource["sha256"], hex.EncodeToString(imageHash[:]))
	}
	if err := ValidateHTML(html); err != nil {
		t.Fatalf("ValidateHTML rejected markdown image output: %v", err)
	}
}

func TestMarkdownImagePolicyErrors(t *testing.T) {
	tests := map[string]struct {
		body  string
		setup func(string)
		want  string
	}{
		"remote https": {
			body: "![Remote](https://example.org/hero.png)",
			want: "remote markdown images are not supported",
		},
		"protocol relative": {
			body: "![Remote](//example.org/hero.png)",
			want: "remote markdown images are not supported",
		},
		"path traversal": {
			body:  "![Escape](../hero.png)",
			setup: func(string) {},
			want:  "image path escapes content directory",
		},
		"absolute path": {
			body:  "![Escape](/tmp/hero.png)",
			setup: func(string) {},
			want:  "image path escapes content directory",
		},
		"missing file": {
			body: "![Missing](assets/missing.png)",
			setup: func(pageDir string) {
				if err := os.MkdirAll(filepath.Join(pageDir, "assets"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			want: "no such file or directory",
		},
		"unsupported svg": {
			body: "![SVG](assets/hero.svg)",
			setup: func(pageDir string) {
				writeText(t, filepath.Join(pageDir, "assets", "hero.svg"), "<svg></svg>")
			},
			want: "unsupported image extension: svg",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			dir := testSite(t)
			pageDir := filepath.Join(dir, "content", "pages", "index")
			if tc.setup != nil {
				tc.setup(pageDir)
				writeMarkdownIndexBundle(t, dir, tc.body)
			} else {
				writeMarkdownIndex(t, dir, tc.body)
			}
			err := BuildSite(BuildOptions{SiteDir: dir})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("BuildSite error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFlatMarkdownImageRequiresBundle(t *testing.T) {
	dir := testSite(t)
	writeMarkdownIndex(t, dir, "![Missing](assets/missing.png)")
	err := BuildSite(BuildOptions{SiteDir: dir})
	if err == nil || !strings.Contains(err.Error(), "local images require bundle form") {
		t.Fatalf("BuildSite error = %v, want bundle-required image error", err)
	}
}

func TestEmbedImageValidation(t *testing.T) {
	root := t.TempDir()
	page := Page{Kind: "post", Slug: "x", contentDir: filepath.Join(root, "x")}
	asset := filepath.Join(page.contentDir, "assets", "x.png")
	writeText(t, asset, classicSamplePNG())
	writeText(t, filepath.Join(root, "x.png"), classicSamplePNG())
	writeText(t, filepath.Join(page.contentDir, "assets", "hero.svg"), "<svg></svg>")
	tag, _, err := embedImage(page, "assets/x.png", "Alt")
	if err != nil || !strings.Contains(string(tag), `alt="Alt"`) {
		t.Fatalf("valid image: tag = %q, error = %v", tag, err)
	}
	for _, tc := range []struct{ name, path, alt, want string }{
		{"missing alt", "assets/x.png", "", "image alt text is required"},
		{"parent", "../x.png", "Alt", "image path escapes content directory: ../x.png"},
		{"absolute", asset, "Alt", "image path escapes content directory: " + asset},
		{"extension", "assets/hero.svg", "Alt", "unsupported image extension: svg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := embedImage(page, tc.path, tc.alt); err == nil || err.Error() != tc.want {
				t.Fatalf("embedImage error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestRenderPageBodyFailsClosedWhenBodyIsMissing(t *testing.T) {
	page := Page{Kind: "page", Slug: "index", BodyFormat: bodyFormatHTML, bodyPath: "index.html"}
	_, _, _, err := renderPageBody(page, SiteView{}, nil)
	if err == nil || !strings.Contains(err.Error(), "content body was not loaded") {
		t.Fatalf("renderPageBody error = %v, want body-not-loaded error", err)
	}
}

func TestCSSIsInlined(t *testing.T) {
	dir := testSite(t)
	buildSite(t, dir)
	html := readText(t, filepath.Join(dir, "public", "index.html"))
	if !strings.Contains(html, "<style>\n/*<![CDATA[*/\nbody {") {
		t.Fatalf("generated HTML did not inline CSS:\n%s", html)
	}
}

func TestBuildRejectsCSSImport(t *testing.T) {
	dir := testSite(t)
	writeText(t, filepath.Join(dir, "themes", "default", "assets", "style.css"), "@import 'x.css';")
	err := BuildSite(BuildOptions{SiteDir: dir})
	if err == nil || !strings.Contains(err.Error(), "found @import") {
		t.Fatalf("BuildSite error = %v, want CSS @import refusal", err)
	}
}

func TestBuildRejectsCSSURL(t *testing.T) {
	dir := testSite(t)
	writeText(t, filepath.Join(dir, "themes", "default", "assets", "style.css"), "body { background: url(x.png); }")
	err := BuildSite(BuildOptions{SiteDir: dir})
	if err == nil || !strings.Contains(err.Error(), "resource-loading function url(") {
		t.Fatalf("BuildSite error = %v, want CSS url() refusal", err)
	}
}

func TestBuildRejectsScriptInBody(t *testing.T) {
	dir := testSite(t)
	writeContentSource(t, dir, "page", "index", ".html", []string{"title: Home"}, "<script>alert(1)</script>")
	if err := BuildSite(BuildOptions{SiteDir: dir}); err == nil || !strings.Contains(err.Error(), "JavaScript is not supported: found <script") {
		t.Fatalf("BuildSite error = %v, want script refusal", err)
	}
}

func TestBuildRejectsUnsupportedContentFile(t *testing.T) {
	dir := testSite(t)
	writeText(t, filepath.Join(dir, "content", "pages", "notes.txt"), "notes\n")
	err := BuildSite(BuildOptions{SiteDir: dir})
	if err == nil || !strings.Contains(err.Error(), "unsupported content file") {
		t.Fatalf("BuildSite error = %v, want unsupported content file", err)
	}
}

func TestBuildRejectsFlatBundleCollision(t *testing.T) {
	dir := testSite(t)
	writeContentSource(t, dir, "page", "about", ".md", []string{"title: About"}, "About.\n")
	writeContentBundleSource(t, dir, "page", "about", ".md", []string{"title: About Bundle"}, "About bundle.\n")
	err := BuildSite(BuildOptions{SiteDir: dir})
	if err == nil || !strings.Contains(err.Error(), "content slug collision") {
		t.Fatalf("BuildSite error = %v, want slug collision", err)
	}
}

func TestGeneratedRoutesMatchSpec(t *testing.T) {
	dir := testSite(t)
	if err := NewContent(dir, "page", "about", "About"); err != nil {
		t.Fatalf("NewContent page: %v", err)
	}
	if err := NewContent(dir, "post", "hello-world", "Hello World"); err != nil {
		t.Fatalf("NewContent post: %v", err)
	}
	buildSite(t, dir)
	for _, rel := range []string{
		filepath.Join("public", "index.html"),
		filepath.Join("public", "about", "index.html"),
		filepath.Join("public", "posts", "hello-world", "index.html"),
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Fatalf("expected route output %s: %v", rel, err)
		}
	}
}

func TestClassicXHTMLStarterBuildsFlatPages(t *testing.T) {
	dir := t.TempDir()
	if err := InitSiteWithStarter(dir, starterClassicXHTML); err != nil {
		t.Fatalf("InitSiteWithStarter classic-xhtml: %v", err)
	}
	buildSite(t, dir)
	for _, rel := range []string{
		filepath.Join("public", "index.html"),
		filepath.Join("public", "about.html"),
		filepath.Join("public", "sample.html"),
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Fatalf("expected flat output %s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "public", "kore.html")); !os.IsNotExist(err) {
		t.Fatalf("classic-xhtml should not generate kore.html: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "public", "about", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("classic-xhtml should not generate nested about/index.html: %v", err)
	}
	html := readText(t, filepath.Join(dir, "public", "sample.html"))
	if !strings.Contains(html, `<!DOCTYPE html>`) {
		t.Fatalf("sample output missing XHTML doctype:\n%s", html)
	}
	for _, want := range []string{
		`<h1>Markdown Capability Sample</h1>`,
		`<a href="https://example.org">HTTPS links</a>`,
		`<em>emphasis</em>`,
		`<strong>strong text</strong>`,
		`<code>inline code</code>`,
		`src="data:image/png;base64,`,
		`<ul class="task-list">`,
		`<table>`,
		`<pre><code>No scripts.`,
		`<hr />`,
		`<h2 id="sample-section">`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("sample output missing %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, `src="assets/sample.png"`) || strings.Contains(html, `src="http://`) || strings.Contains(html, `src="https://`) || strings.Contains(html, `src="//`) {
		t.Fatalf("sample output contains external or unembedded image reference:\n%s", html)
	}
	file, err := os.ReadFile(filepath.Join(dir, "content", "pages", "sample", "assets", "sample.png"))
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := base64.StdEncoding.DecodeString(between(html, `src="data:image/png;base64,`, `"`))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"sample.png": file, "embedded image": embedded} {
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if !bytes.Equal(file, embedded) {
		t.Error("embedded image differs from sample.png")
	}
}

func TestIndexPostCannotOverwriteHomepage(t *testing.T) {
	for _, starter := range starterNames {
		t.Run(starter, func(t *testing.T) {
			dir := t.TempDir()
			if err := InitSiteWithStarter(dir, starter); err != nil {
				t.Fatal(err)
			}
			buildSite(t, dir)
			home := filepath.Join(dir, "public", "index.html")
			before := readText(t, home)
			writeContentSource(t, dir, "post", "index", ".md", []string{"title: Index Post"}, "Unique post body.\n")
			if err := BuildSite(BuildOptions{SiteDir: dir, Force: true}); err != nil {
				t.Fatal(err)
			}
			if got := readText(t, home); strings.Contains(got, "Unique post body.") || !strings.Contains(got, "<title>") {
				t.Fatal("index post replaced homepage")
			}
			// The default theme may add a post link to the homepage; its page
			// identity must remain unchanged even when that navigation changes.
			oldManifest := decodeManifestMap(t, before)
			newManifest := decodeManifestMap(t, readText(t, home))
			if oldManifest["page"].(map[string]any)["kind"] != "page" || newManifest["page"].(map[string]any)["kind"] != "page" {
				t.Fatal("homepage manifest changed kind")
			}
			postPath := filepath.Join(dir, "public", "posts", "index", "index.html")
			if starter == starterClassicXHTML {
				postPath = filepath.Join(dir, "public", "posts", "index.html")
			}
			post := readText(t, postPath)
			if !strings.Contains(post, "Unique post body.") {
				t.Fatal("post body missing from its own route")
			}
			manifest := decodeManifestMap(t, post)
			if manifest["page"].(map[string]any)["kind"] != "post" {
				t.Fatal("post manifest lost identity")
			}
		})
	}
}

func TestStartersEmitManifestForEveryPage(t *testing.T) {
	for _, starter := range starterNames {
		t.Run(starter, func(t *testing.T) {
			dir := t.TempDir()
			if err := InitSiteWithStarter(dir, starter); err != nil {
				t.Fatal(err)
			}
			buildSite(t, dir)
			count := 0
			err := filepath.WalkDir(filepath.Join(dir, "public"), func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() || filepath.Ext(path) != ".html" {
					return nil
				}
				count++
				manifest := decodeManifestMap(t, readText(t, path))
				if manifest["profile"] != Profile || resourceWithKind(manifest, "css") == nil {
					t.Fatalf("%s missing profile or stylesheet inventory", path)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if count == 0 {
				t.Fatal("no generated pages")
			}
		})
	}
}

func TestPostSortingIsDeterministic(t *testing.T) {
	dir := testSite(t)
	writePost(t, dir, "b", "B", "2026-06-01T00:00:00Z", false)
	writePost(t, dir, "a", "A", "2026-06-01T00:00:00Z", false)
	writePost(t, dir, "z", "Z", "", false)
	writePost(t, dir, "c", "C", "2026-06-02T00:00:00Z", false)
	siteCfg, err := LoadSiteConfig(dir)
	if err != nil {
		t.Fatalf("LoadSiteConfig: %v", err)
	}
	_, posts, err := LoadContent(dir, siteCfg)
	if err != nil {
		t.Fatalf("LoadContent: %v", err)
	}
	got := []string{posts[0].Slug, posts[1].Slug, posts[2].Slug, posts[3].Slug}
	want := []string{"c", "a", "b", "z"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("post order = %v, want %v", got, want)
		}
	}
}

func TestRepeatedUnsignedBuildsAreByteIdentical(t *testing.T) {
	dir := testSite(t)
	buildSite(t, dir)
	first := readText(t, filepath.Join(dir, "public", "index.html"))
	buildSite(t, dir)
	second := readText(t, filepath.Join(dir, "public", "index.html"))
	if first != second {
		t.Fatalf("repeated unsigned build changed output")
	}
}

func TestDraftFieldCaseBeforePublication(t *testing.T) {
	dir := testSite(t)
	index := filepath.Join(dir, "public", "index.html")
	writeText(t, index, "last build")
	output := filepath.Join(dir, "public", "work", "index.html")
	write := func(field string) string {
		return writeContentSource(t, dir, "page", "work", ".md",
			[]string{"title: Work", "DraftNotes: external metadata", field}, "New text.")
	}
	path := write("Draft: true")
	opts := BuildOptions{SiteDir: dir, Force: true, Unsigned: true}
	if err := BuildSite(opts); err == nil || !strings.Contains(err.Error(), path+`:4: invalid front matter: use "draft"`) {
		t.Fatalf("expected a draft spelling diagnostic, got %v", err)
	}
	if readText(t, index) != "last build" {
		t.Fatal("failed build replaced the last page")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("unexpected output after refusal: %v", err)
	}
	write("draft: TRUE")
	if err := BuildSite(opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("draft was published or stat failed: %v", err)
	}
	write("draft: false")
	if err := BuildSite(opts); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readText(t, output), "New text.") {
		t.Fatal("explicitly published page missing")
	}
}

func TestBuildSkipsDrafts(t *testing.T) {
	dir := testSite(t)
	writePost(t, dir, "draft-post", "Draft Post", "2026-06-01T00:00:00Z", true)
	buildSite(t, dir)
	if _, err := os.Stat(filepath.Join(dir, "public", "posts", "draft-post", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("draft output exists or unexpected stat error: %v", err)
	}
}

func TestBuildRequiresPublishableContent(t *testing.T) {
	for _, index := range []string{"index.html", "index.gmi"} {
		t.Run(index, func(t *testing.T) {
			var dir string
			if index == "index.gmi" {
				dir = geminiSite(t, "")
			} else {
				dir = testSite(t)
				if err := os.RemoveAll(filepath.Join(dir, "content")); err != nil {
					t.Fatal(err)
				}
			}
			sentinel := filepath.Join(dir, "public", "previous")
			writeText(t, sentinel, "last build")
			refuse := func(want string) {
				t.Helper()
				for _, force := range []bool{false, true} {
					err := BuildSite(BuildOptions{SiteDir: dir, Force: force})
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("force=%t: want %q, got %v", force, want, err)
					}
					if readText(t, sentinel) != "last build" {
						t.Fatalf("force=%t: changed previous build", force)
					}
				}
			}
			refuse("no pages or posts found")
			writeContentSource(t, dir, "page", "index", ".md", []string{"title: Home", "draft: true"}, "Draft.")
			refuse("all pages and posts are drafts")

			writeContentSource(t, dir, "page", "index", ".md", []string{"title: Home"}, "Published.")
			if err := BuildSite(BuildOptions{SiteDir: dir, Force: true}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(readText(t, filepath.Join(dir, "public", index)), "Published.") {
				t.Fatal("published page missing")
			}
			if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
				t.Fatalf("expected previous build to be replaced, got %v", err)
			}
		})
	}
}

func TestForceBuildFailurePreservesExistingOutput(t *testing.T) {
	dir := testSite(t)
	buildSite(t, dir)
	outputPath := filepath.Join(dir, "public", "index.html")
	before := readText(t, outputPath)
	writeContentSource(t, dir, "page", "index", ".html", []string{"title: Home"}, "<script>alert(1)</script>")
	err := BuildSite(BuildOptions{SiteDir: dir, Force: true})
	if err == nil || !strings.Contains(err.Error(), "JavaScript is not supported") {
		t.Fatalf("expected validation failure, got %v", err)
	}
	after := readText(t, outputPath)
	if after != before {
		t.Fatalf("force build failure changed existing output")
	}
}

func TestForceRejectsOutputDirContainingSite(t *testing.T) {
	dir := testSite(t)
	err := BuildSite(BuildOptions{SiteDir: dir, OutDir: ".", Force: true})
	if err == nil || !strings.Contains(err.Error(), "refusing to remove output directory that contains site directory") {
		t.Fatalf("expected force output guard, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "smol.json")); statErr != nil {
		t.Fatalf("site was removed or became unreadable: %v", statErr)
	}
}

func TestForceRejectsSourceOutputDir(t *testing.T) {
	dir := testSite(t)
	err := BuildSite(BuildOptions{SiteDir: dir, OutDir: "content", Force: true})
	if err == nil || !strings.Contains(err.Error(), "refusing to remove source directory as output") {
		t.Fatalf("expected source output guard, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "content", "pages", "index.html")); statErr != nil {
		t.Fatalf("content was removed or became unreadable: %v", statErr)
	}
}

func TestBuildRejectsThemePathEscapes(t *testing.T) {
	for _, tc := range []struct{ name, path, want string }{
		{"css", "assets/style.css", "theme CSS path escapes theme directory"},
		{"template", "templates/index.html.tmpl", "template path escapes theme directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := testSite(t)
			theme := filepath.Join(dir, "themes", "default")
			other := "../" + filepath.Base(tc.path)
			writeText(t, filepath.Join(theme, other), readText(t, filepath.Join(theme, tc.path)))
			buildSite(t, dir)
			replaceInFile(t, filepath.Join(theme, "theme.json"), tc.path, other)
			want := tc.want + ": " + other
			if err := BuildSite(BuildOptions{SiteDir: dir}); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("BuildSite error = %v, want %q", err, want)
			}
		})
	}
}

func TestManifestRecordsCSSAndImageHashes(t *testing.T) {
	dir := testSite(t)
	postDir := filepath.Join(dir, "content", "posts", "hello-world")
	imageBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	writeBytes(t, filepath.Join(postDir, "assets", "hero.png"), imageBytes)
	writeContentBundleSource(t, dir, "post", "hello-world", ".html", []string{"title: Hello World"}, `{{image "assets/hero.png" "Hero image"}}`)
	buildSite(t, dir)
	html := readText(t, filepath.Join(dir, "public", "posts", "hello-world", "index.html"))
	manifest := decodeManifestMap(t, html)

	cssResource := resourceWithKind(manifest, "css")
	if cssResource == nil {
		t.Fatalf("manifest missing CSS resource: %#v", manifest["resources"])
	}
	cssBytes, err := os.ReadFile(filepath.Join(dir, "themes", "default", "assets", "style.css"))
	if err != nil {
		t.Fatalf("Read CSS: %v", err)
	}
	cssHash := sha256.Sum256(cssBytes)
	if cssResource["sha256"] != hex.EncodeToString(cssHash[:]) {
		t.Fatalf("CSS sha256 = %v, want %s", cssResource["sha256"], hex.EncodeToString(cssHash[:]))
	}

	imageResource := resourceWithKind(manifest, "image")
	if imageResource == nil {
		t.Fatalf("manifest missing image resource: %#v", manifest["resources"])
	}
	imageHash := sha256.Sum256(imageBytes)
	if imageResource["sha256"] != hex.EncodeToString(imageHash[:]) {
		t.Fatalf("image sha256 = %v, want %s", imageResource["sha256"], hex.EncodeToString(imageHash[:]))
	}
}

func writePost(t *testing.T, dir, slug, title, published string, draft bool) {
	t.Helper()
	fields := []string{"title: " + quoteFrontMatterString(title)}
	if published != "" {
		fields = append(fields, "published_utc: "+published, "updated_utc: "+published)
	}
	if draft {
		fields = append(fields, "draft: true")
	}
	writeContentSource(t, dir, "post", slug, ".html", fields, "<p>Post.</p>\n")
}

func writeMarkdownIndex(t *testing.T, dir, body string) {
	t.Helper()
	removeStarterIndexHTML(t, dir)
	writeContentSource(t, dir, "page", "index", ".md", []string{"title: Home", "summary: Home page."}, body+"\n")
}

func writeMarkdownIndexBundle(t *testing.T, dir, body string) {
	t.Helper()
	removeStarterIndexHTML(t, dir)
	writeContentBundleSource(t, dir, "page", "index", ".md", []string{"title: Home", "summary: Home page."}, body+"\n")
}

func removeStarterIndexHTML(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "content", "pages", "index.html")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatalf("Remove(%s): %v", path, err)
	}
}
