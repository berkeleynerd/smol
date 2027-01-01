package main

import (
	"strings"
	"testing"
)

func TestMarkdownHeadingHashPunctuation(t *testing.T) {
	const input = "## Learn C#\n\n### Use C# ###\n\n## MAX_RETRY_COUNT"
	body, toc, err := RenderMarkdownXHTMLDocument(input, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if body != "<h2 id=\"learn-c\">Learn C#</h2>\n<h3>Use C#</h3>\n<h2 id=\"max-retry-count\">MAX_RETRY_COUNT</h2>" {
		t.Errorf("heading text changed: %q", body)
	}
	if len(toc) != 2 || toc[0].Href != "#learn-c" || toc[0].Text != "Learn C#" ||
		toc[1].Href != "#max-retry-count" || toc[1].Text != "MAX_RETRY_COUNT" {
		t.Errorf("unexpected contents entry: %#v", toc)
	}
	if gem, err := RenderMarkdownGemtext(input); err != nil || gem != "## Learn C#\n\n### Use C#\n\n## MAX_RETRY_COUNT" {
		t.Errorf("Gemtext headings = %q, %v", gem, err)
	}
}

func TestMarkdownLiteralPunctuationAndEmphasis(t *testing.T) {
	const input = `MAX_RETRY_COUNT = 2 * 3 * 4 = 2*3*4. R\&D; *one* _two_ **three** __four__.`
	if err := ValidateMarkdownSource(input, 1); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`R&D;`, `R\\&D;`} {
		if err := ValidateMarkdownSource(raw, 1); err == nil || !strings.Contains(err.Error(), "HTML character entities") {
			t.Errorf("expected entity rejection for %q, got %v", raw, err)
		}
	}
	const want = "<p>MAX_RETRY_COUNT = 2 * 3 * 4 = 2*3*4. R&amp;D; <em>one</em> <em>two</em> <strong>three</strong> <strong>four</strong>.</p>"
	for name, render := range map[string]func(string) (string, error){
		"XHTML":     RenderMarkdownXHTML,
		"annotated": RenderAnnotatedMarkdownXHTML,
	} {
		if got, err := render(input); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
	if gem, err := RenderMarkdownGemtext(input); err != nil || gem != "MAX_RETRY_COUNT = 2 * 3 * 4 = 2*3*4. R&D; one two three four." {
		t.Errorf("Gemtext = %q, %v", gem, err)
	}
}

func TestMarkdownSingleMarkersSkipDoubledMarkers(t *testing.T) {
	for _, tc := range []struct{ input, xhtml, gem string }{
		{"*a **b** c*", "<em>a <strong>b</strong> c</em>", "a b c"},
		{"_d __e__ f_", "<em>d <strong>e</strong> f</em>", "d e f"},
		{"2**3 and 2**4.", "2**3 and 2**4.", "2**3 and 2**4."},
		{`\**foo*`, "*<em>foo</em>", "*foo"},
		{"**a***b*", "<strong>a</strong><em>b</em>", "ab"},
		{"*b***a**", "<em>b</em><strong>a</strong>", "ba"},
		{"*a **b***.", "<em>a <strong>b</strong></em>.", "a b."},
	} {
		for _, render := range []func(string) (string, error){RenderMarkdownXHTML, RenderAnnotatedMarkdownXHTML} {
			if got, err := render(tc.input); err != nil || got != "<p>"+tc.xhtml+"</p>" {
				t.Errorf("XHTML for %q = %q, %v", tc.input, got, err)
			}
		}
		if gem, err := RenderMarkdownGemtext(tc.input); err != nil || gem != tc.gem {
			t.Errorf("Gemtext for %q = %q, %v", tc.input, gem, err)
		}
	}
}
