package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"
)

type BuildOptions struct {
	SiteDir             string
	OutDir              string
	SignKey             string
	SignKeySource       bool
	AttestPath          string
	Unsigned            bool
	Force               bool
	Stdout              io.Writer
	attestExecutableDir string
	attestLookPath      func(string) (string, error)
}

type SmolView struct {
	Version                  string
	Profile                  string
	InlineCSS                template.CSS
	ManifestComment          template.HTML
	AuthoredContentOpen      template.HTML
	AuthoredContentClose     template.HTML
	GeneratedNavigationOpen  template.HTML
	GeneratedNavigationClose template.HTML
}

type TemplateRoot struct {
	Site    SiteView
	Page    Page
	Pages   []Page
	Posts   []Page
	Nav     []NavItem
	PageNav PageNavigation
	Smol    SmolView
}

type renderResult struct {
	page      Page
	route     string
	tempPath  string
	finalPath string
}

func BuildSite(opts BuildOptions) error {
	if opts.SiteDir == "" {
		opts.SiteDir = "."
	}
	if opts.OutDir == "" {
		opts.OutDir = "public"
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	siteDir, err := filepath.Abs(opts.SiteDir)
	if err != nil {
		return err
	}
	siteCfg, err := LoadSiteConfig(siteDir)
	if err != nil {
		return err
	}
	if opts.Unsigned {
		opts.SignKey = ""
	} else if opts.SignKey == "" && !opts.SignKeySource {
		opts.SignKey = siteCfg.SignKey
	}
	outDir := resolveOutputDir(siteDir, opts.OutDir)
	if opts.Force {
		if err := validateForceOutputDir(siteDir, outDir); err != nil {
			return err
		}
	}
	site, err := siteView(siteCfg)
	if err != nil {
		return err
	}
	if siteCfg.OutputMode == outputModeFlatGemini {
		return buildGeminiCapsule(siteDir, siteCfg, opts)
	}
	themeDir := filepath.Join(siteDir, "themes", siteCfg.Theme)
	themeCfg, err := LoadThemeConfig(themeDir)
	if err != nil {
		return err
	}
	pages, posts, err := loadBuildContent(siteDir, siteCfg)
	if err != nil {
		return err
	}
	outputs := make(map[string]Page)
	for _, page := range append(append([]Page{}, pages...), posts...) {
		path := outputPathFor(outDir, page.URL)
		if previous, exists := outputs[path]; exists {
			return fmt.Errorf("output collision: %s %q and %s %q both write %s", previous.Kind, previous.Slug, page.Kind, page.Slug, path)
		}
		outputs[path] = page
	}
	css, cssResources, err := loadThemeCSS(themeDir, themeCfg)
	if err != nil {
		return err
	}
	if err := ValidateCSS(css); err != nil {
		return err
	}

	tempDir, err := os.MkdirTemp(siteDir, ".smol-build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)

	attestTool := ""
	if opts.SignKey != "" {
		attestTool, err = ResolveAttestTool(AttestResolverOptions{
			ExplicitPath:  opts.AttestPath,
			ExecutableDir: opts.attestExecutableDir,
			TempDir:       tempDir,
			Stdout:        opts.Stdout,
			LookPath:      opts.attestLookPath,
		})
		if err != nil {
			return err
		}
	}

	results := []renderResult{}
	for _, page := range append(append([]Page{}, pages...), posts...) {
		rendered, imageResources, tocEntries, err := renderPageBody(page, site, siteCfg.Nav)
		if err != nil {
			return fmt.Errorf("%s %q: %w", page.Kind, page.Slug, err)
		}
		if err := validateNoReservedRegionMarkers(page, rendered); err != nil {
			return err
		}
		if err := ValidateHTML(rendered); err != nil {
			return err
		}
		page.ContentHTML = template.HTML(rendered)
		page.TOC = tocEntries
		root := TemplateRoot{
			Site:    site,
			Page:    page,
			Pages:   pages,
			Posts:   posts,
			Nav:     siteCfg.Nav,
			PageNav: page.Navigation,
			Smol: SmolView{
				Version:                  Version,
				Profile:                  Profile,
				InlineCSS:                template.CSS("/*<![CDATA[*/\n" + css + "\n/*]]>*/"),
				AuthoredContentOpen:      template.HTML(authoredContentOpen),
				AuthoredContentClose:     template.HTML(authoredContentClose),
				GeneratedNavigationOpen:  template.HTML(generatedNavigationOpen),
				GeneratedNavigationClose: template.HTML(generatedNavigationClose),
			},
		}
		html, err := renderXHTMLPage(themeDir, themeCfg, site, page, cssResources, imageResources, root)
		if err != nil {
			return err
		}
		if err := CheckHTML(html); err != nil {
			return err
		}
		if err := ValidateXHTMLDocument(html); err != nil {
			return err
		}
		tempPath := outputPathFor(tempDir, page.URL)
		if err := atomicWriteFile(tempPath, []byte(html), 0o644); err != nil {
			return err
		}
		results = append(results, renderResult{
			page:      page,
			route:     page.URL,
			tempPath:  tempPath,
			finalPath: outputPathFor(outDir, page.URL),
		})
	}

	// Finish and validate every signed document in staging before replacing any
	// existing output. A signer must not introduce non-XML bytes or markup.
	for i := range results {
		result := &results[i]
		if opts.SignKey != "" {
			signedPath := result.tempPath + ".signed"
			if err := SignHTML(attestTool, opts.SignKey, result.tempPath, signedPath); err != nil {
				return err
			}
			data, err := os.ReadFile(signedPath)
			if err != nil {
				return err
			}
			if err := CheckHTML(string(data)); err != nil {
				return fmt.Errorf("signed %s: %w", result.route, err)
			}
			if err := ValidateXHTMLDocument(string(data)); err != nil {
				return fmt.Errorf("signed %s: %w", result.route, err)
			}
			result.tempPath = signedPath
		}
		if err := writeGzipSibling(result.tempPath); err != nil {
			return err
		}
	}
	if opts.Force {
		if err := os.RemoveAll(outDir); err != nil {
			return err
		}
	}
	for _, result := range results {
		for _, suffix := range []string{"", ".gz"} {
			data, err := os.ReadFile(result.tempPath + suffix)
			if err != nil {
				return err
			}
			if err := atomicWriteFile(result.finalPath+suffix, data, 0o644); err != nil {
				return err
			}
		}
		verb := "built"
		if opts.SignKey != "" {
			verb = "signed"
		}
		fmt.Fprintf(opts.Stdout, "%s: %s\n", verb, cleanSlash(relativeDisplay(siteDir, result.finalPath)))
	}
	if opts.SignKey == "" {
		fmt.Fprintln(opts.Stdout, "note: generated unsigned HTML; run with --sign or --sign-key to create attested pages")
	}
	return nil
}

// writeGzipSibling writes a deterministic best-compression gzip of the final
// page bytes next to it, so static servers can serve precompressed content
// that decompresses to exactly the attested file.
func writeGzipSibling(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := zw.Write(data); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return atomicWriteFile(path+".gz", buf.Bytes(), 0o644)
}

// Match the exact bundle inside a rendered style element, including the
// CDATA wrapper. Template conditionals can omit it on individual pages.
func embedsThemeCSS(document string, bundle template.CSS) bool {
	tokens := html.NewTokenizer(strings.NewReader(document))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken:
			name, _ := tokens.TagName()
			if string(name) == "style" && tokens.Next() == html.TextToken && bytes.Contains(tokens.Raw(), []byte(bundle)) {
				return true
			}
		}
	}
}

func renderXHTMLPage(themeDir string, themeCfg ThemeConfig, site SiteView, page Page, cssResources, imageResources []ManifestResource, root TemplateRoot) (string, error) {
	resources := slices.Concat(cssResources, imageResources)
	comment, err := ManifestComment(site, page, resources, nil)
	if err != nil {
		return "", err
	}
	root.Smol.ManifestComment = template.HTML(comment)
	passOneHTML, err := renderFullPage(themeDir, themeCfg, page.Kind, page.Slug, root)
	if err != nil {
		return "", err
	}
	includesCSS := len(cssResources) > 0 && embedsThemeCSS(passOneHTML, root.Smol.InlineCSS)
	if !includesCSS {
		resources = imageResources
	}
	hashes, err := regionHashes(passOneHTML)
	if err != nil {
		return "", fmt.Errorf("%s %q region hashing: %w", page.Kind, page.Slug, err)
	}
	comment, err = ManifestComment(site, page, resources, manifestRegionsFromHashes(hashes))
	if err != nil {
		return "", err
	}
	root.Smol.ManifestComment = template.HTML(comment)
	html, err := renderFullPage(themeDir, themeCfg, page.Kind, page.Slug, root)
	if err != nil {
		return "", err
	}
	if len(cssResources) > 0 && embedsThemeCSS(html, root.Smol.InlineCSS) != includesCSS {
		return "", fmt.Errorf("%s %q: inline theme CSS changed between manifest passes", page.Kind, page.Slug)
	}
	finalHashes, err := regionHashes(html)
	if err != nil {
		return "", fmt.Errorf("%s %q final region hashing: %w", page.Kind, page.Slug, err)
	}
	if err := compareRegionHashes(hashes, finalHashes); err != nil {
		return "", fmt.Errorf("%s %q region content changed between manifest passes: %w; ensure manifest output is outside marked regions", page.Kind, page.Slug, err)
	}
	return html, nil
}

func resolveOutputDir(siteDir, outDir string) string {
	if filepath.IsAbs(outDir) {
		return filepath.Clean(outDir)
	}
	return filepath.Clean(filepath.Join(siteDir, outDir))
}

func validateForceOutputDir(siteDir, outDir string) error {
	// Keep lexical guards as well as filesystem guards: neither a source alias
	// nor a source directory redirected elsewhere should become build output.
	if err := checkForceOutputPaths(filepath.Clean(siteDir), filepath.Clean(outDir)); err != nil {
		return err
	}
	realSite, err := resolveExistingAncestors(siteDir)
	if err != nil {
		return fmt.Errorf("resolve site directory: %w", err)
	}
	realOut, err := resolveExistingAncestors(outDir)
	if err != nil {
		return fmt.Errorf("resolve output directory: %w", err)
	}
	if err := checkForceOutputPaths(realSite, realOut); err != nil {
		return err
	}
	for _, name := range []string{"content", "themes", ".git"} {
		source, err := resolveExistingAncestors(filepath.Join(siteDir, name))
		if err != nil {
			return fmt.Errorf("resolve source directory: %w", err)
		}
		refusal := fmt.Errorf("refusing to remove source directory as output: %s", outDir)
		if err := rejectPathWithin(source, realOut, refusal); err != nil {
			return err
		}
		if err := rejectPathWithin(realOut, source, refusal); err != nil {
			return err
		}
	}
	// RemoveAll would unlink the final component and leave the served
	// directory stale. A symlink in a parent component is still allowed.
	info, err := os.Lstat(filepath.Clean(outDir))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing forced build because the output directory is a symlink: %s", outDir)
	}
	return nil
}

func checkForceOutputPaths(siteDir, outDir string) error {
	refusal := fmt.Errorf("refusing to remove output directory that contains site directory: %s", outDir)
	if err := rejectPathWithin(outDir, siteDir, refusal); err != nil {
		return err
	}
	refusal = fmt.Errorf("refusing to remove source directory as output: %s", outDir)
	for _, name := range []string{"content", "themes", ".git"} {
		if err := rejectPathWithin(filepath.Join(siteDir, name), outDir, refusal); err != nil {
			return err
		}
	}
	return nil
}

// EvalSymlinks requires an existing final path. Walk back only across missing
// components, resolve the existing prefix, then append the absent suffix. A
// dangling symlink is an existing entry and must fail resolution, not be skipped.
func resolveExistingAncestors(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	prefix, suffix := absolute, ""
	for {
		_, err := os.Lstat(prefix)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(prefix)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, suffix), nil
		}
		if !os.IsNotExist(err) || filepath.Dir(prefix) == prefix {
			return "", err
		}
		suffix = filepath.Join(filepath.Base(prefix), suffix)
		prefix = filepath.Dir(prefix)
	}
}

// Check spelling even for missing paths. For existing directories let the
// filesystem decide whether two spellings refer to the same directory.
func rejectPathWithin(parent, child string, refusal error) error {
	rel, err := filepath.Rel(parent, child)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return refusal
	}
	root, err := os.Stat(parent)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// The output may not exist yet. Check every existing ancestor as well.
	for {
		info, err := os.Stat(child)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && os.SameFile(root, info) {
			return refusal
		}
		next := filepath.Dir(child)
		if next == child {
			return nil
		}
		child = next
	}
}

func renderPageBody(page Page, site SiteView, nav []NavItem) (string, []ManifestResource, []TOCEntry, error) {
	body := page.body
	if body == nil {
		return "", nil, nil, fmt.Errorf("content body was not loaded for %s %q", page.Kind, page.Slug)
	}
	if page.BodyFormat == bodyFormatMarkdownXHTML {
		if err := ValidateMarkdownSource(string(body), page.bodyLine); err != nil {
			return "", nil, nil, err
		}
		var resources []ManifestResource
		renderMarkdown := RenderMarkdownXHTMLDocument
		if hasAnnotatedTextExtension(page.markdownExtensions) {
			renderMarkdown = RenderAnnotatedMarkdownXHTMLDocument
		}
		html, toc, err := renderMarkdown(string(body), func(path, alt, title string) (string, error) {
			html, resource, err := embedImageWithTitle(page, path, alt, title)
			if err != nil {
				return "", err
			}
			resources = append(resources, resource)
			return string(html), nil
		}, page.tocRequested)
		if err != nil {
			return "", nil, nil, err
		}
		return html, resources, toc, nil
	}
	if page.BodyFormat == bodyFormatGemtext {
		html, err := RenderGemtextXHTML(string(body))
		if err != nil {
			return "", nil, nil, err
		}
		return html, nil, nil, nil
	}
	var resources []ManifestResource
	funcs := template.FuncMap{
		"image": func(path, alt string) (template.HTML, error) {
			html, resource, err := embedImage(page, path, alt)
			if err != nil {
				return "", err
			}
			resources = append(resources, resource)
			return html, nil
		},
		"date": formatDate,
	}
	tmpl, err := template.New("body").Funcs(funcs).Parse(string(body))
	if err != nil {
		return "", nil, nil, err
	}
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, TemplateRoot{
		Site: site,
		Page: page,
		Nav:  nav,
		Smol: SmolView{
			Version:                  Version,
			Profile:                  Profile,
			AuthoredContentOpen:      template.HTML(authoredContentOpen),
			AuthoredContentClose:     template.HTML(authoredContentClose),
			GeneratedNavigationOpen:  template.HTML(generatedNavigationOpen),
			GeneratedNavigationClose: template.HTML(generatedNavigationClose),
		},
	})
	if err != nil {
		return "", nil, nil, err
	}
	return buf.String(), resources, nil, nil
}

func embedImage(page Page, path, alt string) (template.HTML, ManifestResource, error) {
	return embedImageWithTitle(page, path, alt, "")
}

func embedImageWithTitle(page Page, path, alt, title string) (template.HTML, ManifestResource, error) {
	if alt == "" {
		return "", ManifestResource{}, fmt.Errorf("image alt text is required")
	}
	if page.contentDir == "" {
		return "", ManifestResource{}, fmt.Errorf("local images require bundle form")
	}
	if filepath.IsAbs(path) || strings.Contains(path, "..") {
		return "", ManifestResource{}, fmt.Errorf("image path escapes content directory: %s", path)
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	mimeType := imageMIME(ext)
	if mimeType == "" {
		return "", ManifestResource{}, fmt.Errorf("unsupported image extension: %s", ext)
	}
	full := filepath.Join(page.contentDir, filepath.FromSlash(path))
	data, err := os.ReadFile(full)
	if err != nil {
		return "", ManifestResource{}, err
	}
	hash := sha256.Sum256(data)
	src := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
	titleAttr := ""
	if title != "" {
		titleAttr = ` title="` + template.HTMLEscapeString(title) + `"`
	}
	tag := `<img src="` + src + `" alt="` + template.HTMLEscapeString(alt) + `"` + titleAttr + ` loading="lazy" decoding="async" />`
	plural := "pages"
	if page.Kind == "post" {
		plural = "posts"
	}
	return template.HTML(tag), ManifestResource{
		Kind:       "image",
		Source:     "content:" + plural + "/" + page.Slug + "/" + filepath.ToSlash(path),
		EmbeddedAs: "data-url",
		SHA256:     hex.EncodeToString(hash[:]),
	}, nil
}

func imageMIME(ext string) string {
	switch ext {
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "avif":
		return "image/avif"
	default:
		return ""
	}
}

func loadThemeCSS(themeDir string, theme ThemeConfig) (string, []ManifestResource, error) {
	var css strings.Builder
	var resources []ManifestResource
	for i, rel := range theme.CSS {
		if filepath.IsAbs(rel) || strings.Contains(rel, "..") {
			return "", nil, fmt.Errorf("theme CSS path escapes theme directory: %s", rel)
		}
		data, err := os.ReadFile(filepath.Join(themeDir, filepath.FromSlash(rel)))
		if err != nil {
			return "", nil, err
		}
		if i > 0 {
			css.WriteByte('\n')
		}
		css.Write(data)
		hash := sha256.Sum256(data)
		resources = append(resources, ManifestResource{
			Kind:       "css",
			Source:     "theme:" + theme.ID + "/" + filepath.ToSlash(rel),
			EmbeddedAs: "inline-style",
			SHA256:     hex.EncodeToString(hash[:]),
		})
	}
	return css.String(), resources, nil
}

func renderFullPage(themeDir string, theme ThemeConfig, kind, slug string, root TemplateRoot) (string, error) {
	templatePath := theme.Templates.Page
	if kind == "post" {
		templatePath = theme.Templates.Post
	}
	if kind == "page" && slug == "index" {
		templatePath = theme.Templates.Index
	}
	if filepath.IsAbs(templatePath) || strings.Contains(templatePath, "..") {
		return "", fmt.Errorf("template path escapes theme directory: %s", templatePath)
	}
	tmpl := template.New("page").Funcs(template.FuncMap{
		"date":   formatDate,
		"indent": indentHTML,
	})
	partialsDir := filepath.Join(themeDir, "partials")
	partials, err := os.ReadDir(partialsDir)
	if err == nil {
		for _, entry := range partials {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tmpl") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(partialsDir, entry.Name()))
			if err != nil {
				return "", err
			}
			name := strings.TrimSuffix(entry.Name(), ".html.tmpl")
			if name == entry.Name() {
				name = strings.TrimSuffix(entry.Name(), ".tmpl")
			}
			if _, err := tmpl.Parse(`{{define "` + name + `"}}` + string(data) + `{{end}}`); err != nil {
				return "", err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(themeDir, filepath.FromSlash(templatePath)))
	if err != nil {
		return "", err
	}
	if _, err := tmpl.Parse(`{{define "__main__"}}` + string(data) + `{{end}}`); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "__main__", root); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func indentHTML(value template.HTML, prefix string) template.HTML {
	text := string(value)
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = prefix + lines[i]
	}
	return template.HTML(strings.Join(lines, "\n"))
}

func formatDate(value, layout string) (string, error) {
	if value == "" {
		return "", nil
	}
	// Resolve numeric offsets independently of the build host's zone names.
	// Keep the source's wall time and offset when formatting the page.
	t, err := time.ParseInLocation(time.RFC3339, value, time.UTC)
	if err != nil {
		return "", fmt.Errorf("invalid RFC3339 timestamp: %s", value)
	}
	return t.Format(layout), nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}

func relativeDisplay(base, path string) string {
	rel, err := filepath.Rel(base, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return path
	}
	return rel
}
