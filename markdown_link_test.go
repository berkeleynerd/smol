package main

import (
	"strings"
	"testing"
)

func TestMarkdownLinkParentheses(t *testing.T) {
	for _, target := range []string{
		"https://example.org/Go_(language)",
		"https://example.org/Go_%28language%29",
		"https://example.org/Go_(language_(details))/more",
	} {
		input := "See ([Go](" + target + "))."
		html, err := RenderMarkdownXHTML(input)
		if want := `<p>See (<a href="` + target + `">Go</a>).</p>`; err != nil || html != want {
			t.Errorf("XHTML for %q = %q, %v, want %q", input, html, err, want)
		}
		gem, err := RenderMarkdownGemtext(input)
		if want := "See (Go).\n\n=> " + target + " Go"; err != nil || gem != want {
			t.Errorf("Gemtext for %q = %q, %v, want %q", input, gem, err, want)
		}
	}
}

func TestMarkdownLinkUnmatchedParenthesis(t *testing.T) {
	for name, render := range map[string]func(string) (string, error){
		"XHTML":   RenderMarkdownXHTML,
		"Gemtext": RenderMarkdownGemtext,
	} {
		got, err := render("[Go](https://example.org/Go_(language)")
		if err == nil || !strings.Contains(err.Error(), "malformed markdown link") {
			t.Errorf("%s returned %q, %v, want a malformed link error", name, got, err)
		}
	}
}
