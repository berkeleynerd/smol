package main

import (
	"strings"
	"testing"
)

func TestMarkdownFencedExamplesStayLiteral(t *testing.T) {
	const example = "````md\n```\n[^1]: Example.\n<p>Literal</p>\n```\n```` text\n<b>Still code</b>\n`````"
	const code = "<pre><code>```\n[^1]: Example.\n&lt;p&gt;Literal&lt;/p&gt;\n```\n```` text\n&lt;b&gt;Still code&lt;/b&gt;</code></pre>"
	const input = example + "\n\nReal.[^1]\n\n[^1]: Actual note."
	if err := ValidateMarkdownSource(input, 1); err != nil {
		t.Fatal(err)
	}
	if err := ValidateMarkdownSource(example+"\n<p>Outside</p>", 1); err == nil || !strings.Contains(err.Error(), "embedded HTML") {
		t.Errorf("expected HTML rejection after closing fence, got %v", err)
	}
	for name, render := range map[string]func(string) (string, error){
		"ordinary":  RenderMarkdownXHTML,
		"annotated": RenderAnnotatedMarkdownXHTML,
	} {
		got, err := render(input)
		if err != nil || !strings.Contains(got, code) || strings.Count(got, `id="cb1"`) != 1 || !strings.Contains(got, "Actual note.") {
			t.Errorf("%s fenced example and note = %q, %v", name, got, err)
		}
	}
}

func TestMarkdownGemtextFencedExamples(t *testing.T) {
	const input = "~~~~md\n~~~\n[^1]: Example.\n~~~~\n\nReal.[^1]\n\n[^1]: Actual note."
	const want = "```\n~~~\n[^1]: Example.\n```\n\nReal. (Actual note.)"
	if got, err := RenderMarkdownGemtext(input); err != nil || got != want {
		t.Errorf("fenced example and note = %q, %v, want %q", got, err, want)
	}
	if _, err := RenderMarkdownGemtext("````\n```\nExample\n```\n````"); err == nil || !strings.Contains(err.Error(), "unsupported gemtext fence line") {
		t.Errorf("expected unsupported nested Gemtext fence, got %v", err)
	}
}
