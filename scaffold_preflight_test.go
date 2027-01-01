package main

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func scaffoldTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			tree[path+"/"] = ""
		} else {
			tree[path] = readText(t, filepath.Join(dir, path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func checkScaffoldConflict(t *testing.T, dir, blocker string, create func() error) {
	t.Helper()
	path := filepath.Join(dir, blocker)
	if strings.HasSuffix(blocker, "/") {
		writeText(t, filepath.Join(path, "index.md"), "existing bundle")
	} else {
		writeText(t, path, "existing file")
	}
	before := scaffoldTree(t, dir)
	if err := create(); err == nil {
		t.Fatalf("accepted conflict at %s", blocker)
	}
	if !maps.Equal(before, scaffoldTree(t, dir)) {
		t.Fatalf("tree changed after refusal at %s", blocker)
	}
	if err := os.Rename(path, filepath.Join(t.TempDir(), "saved")); err != nil {
		t.Fatal(err)
	}
	if err := create(); err != nil {
		t.Fatalf("retry after moving %s: %v", blocker, err)
	}
}

func TestStarterConflictsLeaveTreeUnchanged(t *testing.T) {
	for _, starter := range starterNames {
		blockers := []string{".gitattributes", "themes", "content/pages/index.gmi", "content/pages/index/"}
		if starter == starterClassicXHTML {
			blockers = append(blockers, "content/pages/sample.html", "content/pages/sample/index.gmi",
				"content/pages/sample/assets/sample.png", "themes/classic-xhtml/assets/style.css")
		}
		for _, blocker := range blockers {
			t.Run(starter+"/"+blocker, func(t *testing.T) {
				dir := t.TempDir()
				readme := filepath.Join(dir, "README.md")
				writeText(t, readme, "keep me")
				checkScaffoldConflict(t, dir, blocker, func() error { return InitSiteWithStarter(dir, starter) })
				if readText(t, readme) != "keep me" {
					t.Fatal("unrelated file changed")
				}
			})
		}
	}
}

func TestNewContentChecksAllSourcesWithinKind(t *testing.T) {
	for _, kind := range []string{"page", "post"} {
		for _, suffix := range []string{".html", ".HTML", ".md", ".gmi", "/"} {
			t.Run(kind+suffix, func(t *testing.T) {
				dir := testSite(t)
				other := map[string]string{"page": "post", "post": "page"}[kind]
				if err := NewContent(dir, other, "notes", "Other"); err != nil {
					t.Fatal(err)
				}
				checkScaffoldConflict(t, dir, "content/"+kind+"s/notes"+suffix, func() error {
					return NewContent(dir, kind, "notes", "Notes")
				})
			})
		}
	}
}
