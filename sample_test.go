package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSampleFixtureBuildsFlatFilesAndArticleGolden(t *testing.T) {
	dir := copyFixtureSite(t, filepath.Join("testdata", "sites", "sample"))
	buildSite(t, dir)

	public := filepath.Join(dir, "public")
	for _, name := range []string{"article-1.html", "article-2.html", "article-3.html", "reference.html"} {
		path := filepath.Join(public, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("expected flat output %s: %v", name, err)
		}
		if got := info.Mode().Perm(); got != 0o644 {
			t.Fatalf("%s mode = %o, want 644", name, got)
		}
	}
	if _, err := os.Stat(filepath.Join(public, "article-2", "index.html")); !os.IsNotExist(err) {
		t.Fatalf("nested article-2 output exists or unexpected stat error: %v", err)
	}

	got := readText(t, filepath.Join(public, "article-2.html"))
	want := strings.TrimSuffix(readText(t, filepath.Join("testdata", "golden", "sample", "article-2.html")), "\n")
	assertSameRegion(t, "style", between(got, "<style type=\"text/css\">\n", "</style>"), between(want, "<style type=\"text/css\">\n", "</style>"))
	assertSameRegion(t, "shell prefix", before(got, "<main>\n"), before(want, "<main>\n"))
	assertSameRegion(t, "body", between(got, "<main>\n", "\n</main>"), between(want, "<main>\n", "\n</main>"))
	assertSameRegion(t, "shell suffix", after(got, "\n</main>"), after(want, "\n</main>"))
	if got != want {
		t.Fatalf("generated article-2.html did not match golden")
	}
	if strings.HasSuffix(got, "\n") {
		t.Fatalf("generated article-2.html has trailing newline")
	}
}

func TestReproducibleUnsignedPages(t *testing.T) {
	// The same checked-in digests are used by every operating system.
	want := readText(t, filepath.Join("testdata", "golden", "sample", "SHA256SUMS"))
	synctest.Test(t, func(t *testing.T) {
		build := func() map[string]string {
			t.Helper()
			dir := copyFixtureSite(t, filepath.Join("testdata", "sites", "sample"))
			// File creation uses the real filesystem clock, so set mtimes explicitly.
			now := time.Now()
			if err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				return os.Chtimes(path, now, now)
			}); err != nil {
				t.Fatal(err)
			}
			buildSite(t, dir)
			public := filepath.Join(dir, "public")
			entries, err := os.ReadDir(public)
			if err != nil {
				t.Fatal(err)
			}
			files := make(map[string]string)
			var sums strings.Builder
			for _, entry := range entries {
				name := entry.Name()
				path := filepath.Join(public, name)
				files[name] = readText(t, path)
				if strings.HasSuffix(name, ".html") {
					if gunzipFile(t, path+".gz") != files[name] {
						t.Errorf("gzip differs from %s", name)
					}
					fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256([]byte(files[name])), name)
				}
			}
			if sums.String() != want {
				t.Errorf("unsigned pages differ from sample/SHA256SUMS\ngot:\n%swant:\n%s", sums.String(), want)
			}
			return files
		}
		first := build()
		time.Sleep(48 * time.Hour) // Advance synctest's virtual clock only.
		second := build()
		if len(first) != len(second) {
			t.Fatal("the set of output files changed between builds")
		}
		for name, data := range first {
			if other, ok := second[name]; !ok || other != data {
				t.Errorf("changed across build paths or times: %s", name)
			}
		}
	})
}

func TestReproduciblePageDate(t *testing.T) {
	// A host whose local offset matches the author's must not lend its
	// abbreviation to an RFC3339 timestamp that only specifies an offset.
	local := time.Local
	t.Cleanup(func() { time.Local = local })
	render := func(zone *time.Location) string {
		time.Local = zone
		dir := testSite(t)
		writeContentSource(t, dir, "page", "index", ".html",
			[]string{"title: Date", "published_utc: 2026-07-01T23:15:00-07:00"},
			`<p>{{date .Page.PublishedUTC "2006-01-02 15:04 MST"}}</p>`)
		buildSite(t, dir)
		return readText(t, filepath.Join(dir, "public", "index.html"))
	}
	utc := render(time.UTC)
	if !strings.Contains(utc, "<p>2026-07-01 23:15 -0700</p>") {
		t.Fatal("the date helper lost the author's local date or offset")
	}
	if render(time.FixedZone("PDT", -7*60*60)) != utc {
		t.Fatal("the build host's time zone changed the unsigned page")
	}
}

func copyFixtureSite(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	if err := copyTree(src, dst); err != nil {
		t.Fatalf("copy fixture: %v", err)
	}
	return dst
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func assertSameRegion(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s region mismatch", name)
	}
}

func before(value, marker string) string {
	at := strings.Index(value, marker)
	if at < 0 {
		return value
	}
	return value[:at]
}

func after(value, marker string) string {
	at := strings.Index(value, marker)
	if at < 0 {
		return value
	}
	return value[at+len(marker):]
}

func between(value, start, end string) string {
	startAt := strings.Index(value, start)
	if startAt < 0 {
		return ""
	}
	startAt += len(start)
	endAt := strings.Index(value[startAt:], end)
	if endAt < 0 {
		return ""
	}
	return value[startAt : startAt+endAt]
}
