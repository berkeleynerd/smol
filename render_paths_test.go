package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForceOutputDirectoryIdentity(t *testing.T) {
	root := t.TempDir()
	site := filepath.Join(root, "parent", "site")
	if err := InitSite(site); err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(site, ".git", "sentinel"), "retain Git data")

	// On a case-sensitive volume these are separate, valid output directories.
	// Test the guard directly so a missed refusal never triggers removal.
	for _, tc := range []struct{ original, variant, suffix string }{
		{"parent", "Parent", ""},
		{"parent/site", "parent/Site", ""},
		{"parent/site/content", "parent/site/Content", ""},
		{"parent/site/content", "parent/site/Content", "pages"},
		{"parent/site/content", "parent/site/Content", "missing/output"},
		{"parent/site/themes", "parent/site/Themes", ""},
		{"parent/site/.git", "parent/site/.GIT", ""},
	} {
		t.Run(filepath.Join(tc.variant, tc.suffix), func(t *testing.T) {
			variant := filepath.Join(root, tc.variant)
			if err := os.MkdirAll(variant, 0o755); err != nil {
				t.Fatal(err)
			}
			source, err := os.Stat(filepath.Join(root, tc.original))
			if err != nil {
				t.Fatal(err)
			}
			output, err := os.Stat(variant)
			if err != nil {
				t.Fatal(err)
			}
			err = validateForceOutputDir(site, filepath.Join(variant, tc.suffix))
			if os.SameFile(source, output) {
				if err == nil || !strings.Contains(err.Error(), "refusing to remove") {
					t.Fatalf("expected refusal for a protected directory, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("rejected distinct output directory: %v", err)
			}
		})
	}
}

func TestForceBuildProtectsAliasedSources(t *testing.T) {
	for _, name := range []string{"content", "themes", ".git", "site", "site-parent", "missing-output", "site-alias", "redirected-content", "dangling-output"} {
		t.Run(name, func(t *testing.T) {
			site := testSite(t)
			writeText(t, filepath.Join(site, ".git", "sentinel"), "retain Git data")
			index := filepath.Join(site, "content", "pages", "index.html")
			original := readText(t, index)
			want := "refusing to remove source directory"
			link := filepath.Join(t.TempDir(), "alias")
			siteArg, destination := site, filepath.Join(link, "pages")
			source := filepath.Join(site, "content")
			switch name {
			case "themes", ".git":
				source = filepath.Join(site, name)
				destination = link
			case "site":
				source, destination = site, link
				want = "refusing to remove output directory that contains site directory"
			case "site-parent":
				source, destination = filepath.Dir(site), link
				want = "refusing to remove output directory that contains site directory"
			case "missing-output":
				destination = filepath.Join(link, "absent", "output")
			case "site-alias":
				source, siteArg, destination = site, link, filepath.Join(site, "content", "pages")
			case "redirected-content":
				moved := filepath.Join(t.TempDir(), "content")
				if err := os.Rename(source, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(moved, source); err != nil {
					t.Fatal(err)
				}
				source, destination = moved, filepath.Join(moved, "pages")
			case "dangling-output":
				source = filepath.Join(t.TempDir(), "absent")
				want = "resolve output directory"
			}
			if err := os.Symlink(source, link); err != nil {
				t.Fatal(err)
			}
			err := BuildSite(BuildOptions{SiteDir: siteArg, OutDir: destination, Force: true, Unsigned: true})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q, got %v", want, err)
			}
			if got := readText(t, index); got != original {
				t.Fatal("source changed")
			}
			if got := readText(t, filepath.Join(site, ".git", "sentinel")); got != "retain Git data" {
				t.Fatal("Git data changed")
			}
			if _, err := os.Stat(filepath.Join(site, "themes", "default", "theme.json")); err != nil {
				t.Fatal("theme changed:", err)
			}
		})
	}
}

func TestForceBuildRefusesLinkedOutputDirectory(t *testing.T) {
	site := testSite(t)
	target := t.TempDir()
	link := filepath.Join(site, "served")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(target, "index.html")
	writeText(t, page, "last publication")
	const want = "output directory is a symlink"
	// Check the guard before exercising the forced build.
	if err := validateForceOutputDir(site, link); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected a symlink refusal, got %v", err)
	}
	opts := BuildOptions{SiteDir: site, OutDir: "served" + string(filepath.Separator), Force: true, Unsigned: true}
	if err := BuildSite(opts); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected build to refuse linked output, got %v", err)
	}
	writePublishConfig(t, site, "example.org", "", 22, "/srv/site")
	if err := PublishSite(PublishOptions{SiteDir: site, OutDir: link, DryRun: true}); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected dry run to refuse linked output, got %v", err)
	}
	if dest, err := os.Readlink(link); err != nil || dest != target {
		t.Fatalf("link changed: %q, %v", dest, err)
	}
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != 1 || readText(t, page) != "last publication" {
		t.Fatalf("linked output changed: %v, %v", entries, err)
	}
}

func TestForceBuildAllowsSafeAliasWithMissingOutput(t *testing.T) {
	site := testSite(t)
	external := t.TempDir()
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(external, link); err != nil {
		t.Fatal(err)
	}
	if err := BuildSite(BuildOptions{SiteDir: site, OutDir: filepath.Join(link, "new", "public"), Force: true, Unsigned: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(external, "new", "public", "index.html")); err != nil {
		t.Fatal(err)
	}
}

func TestPublishDryRunRejectsAliasedSourceOutput(t *testing.T) {
	site := testSite(t)
	writePublishConfig(t, site, "example.org", "", 22, "/srv/site")
	link := filepath.Join(t.TempDir(), "content")
	if err := os.Symlink(filepath.Join(site, "content"), link); err != nil {
		t.Fatal(err)
	}
	err := PublishSite(PublishOptions{SiteDir: site, OutDir: filepath.Join(link, "pages"), DryRun: true})
	if err == nil || !strings.Contains(err.Error(), "refusing to remove source directory") {
		t.Fatalf("expected source directory guard on publish dry-run, got %v", err)
	}
}
