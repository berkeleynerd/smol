package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishServingPermissions(t *testing.T) {
	// Use a child process so the snapshot, simulated transfer and remote
	// shell all inherit the mask without changing it for unrelated tests.
	if os.Getenv("SMOL_TEST_UMASK") == "" {
		for _, mask := range []string{"077", "022"} {
			cmd := exec.Command("sh", "-c", `umask "$SMOL_TEST_UMASK" && exec "$0" -test.run '^TestPublishServingPermissions$'`, os.Args[0])
			cmd.Env = append(os.Environ(), "SMOL_TEST_UMASK="+mask)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("umask %s: %v\n%s", mask, err, out)
			}
		}
		return
	}

	t.Run("swap/new", func(t *testing.T) {
		site := geminiSite(t, "")
		source := filepath.Join(site, "public")
		target := filepath.Join(t.TempDir(), "new site")
		writeText(t, filepath.Join(source, "nested", "page.gmi"), "# New page\n")
		if err := PublishSite(PublishOptions{
			SiteDir: site, NoBuild: true, commandRunner: localPublishRunner(t, source),
			Host: "example.invalid", HostSet: true, Path: target, PathSet: true,
		}); err != nil {
			t.Fatal(err)
		}
		for path, want := range map[string]os.FileMode{".": 0700, "nested": 0700, "nested/page.gmi": 0600} {
			info, err := os.Stat(filepath.Join(target, path))
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != want {
				t.Errorf("new site %s: got %04o, want %04o", path, got, want)
			}
		}
	})

	for _, mode := range []string{publishModeSwap, publishModeInPlace} {
		for access, pageMode := range map[os.FileMode]os.FileMode{0755: 0644, 0711: 0644, 0750: 0640, 0700: 0600} {
			t.Run(fmt.Sprintf("%s/%04o", mode, access), func(t *testing.T) {
				site := geminiSite(t, "")
				source := filepath.Join(site, "public")
				target := filepath.Join(t.TempDir(), "live")
				writeText(t, filepath.Join(source, "nested", "page.gmi"), "# Page\n")
				writeText(t, filepath.Join(source, "restricted", "page.gmi"), "# Restricted\n")
				writeText(t, filepath.Join(source, "private.gmi"), "# Updated\n")
				writeText(t, filepath.Join(source, "existing.gmi"), "# Replacement\n")
				private := filepath.Join(target, "private.gmi")
				writeText(t, private, "# Previous\n")
				existing := filepath.Join(target, "existing.gmi")
				writeText(t, existing, "# Previous\n")
				if err := os.Chmod(existing, pageMode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(target, access); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(private, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(target, "restricted"), 0700); err != nil {
					t.Fatal(err)
				}
				checkMode := func(path string, want os.FileMode) {
					t.Helper()
					info, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					if got := info.Mode().Perm(); got != want {
						t.Errorf("%s: got %04o, want %04o", path, got, want)
					}
				}
				runner := localPublishRunner(t, source)
				run := runner.onRun
				runner.onRun = func(command publishCommand) error {
					if err := run(command); err != nil {
						return err
					}
					if command.Name == "scp" {
						args := command.Args
						_, stage, _ := strings.Cut(args[len(args)-1], ":")
						snapshot := filepath.Clean(args[len(args)-2])
						checkMode(snapshot, 0700)
						checkMode(filepath.Join(snapshot, "nested"), 0700)
						checkMode(filepath.Join(snapshot, "nested", "page.gmi"), 0600)
						checkMode(stage, 0700)
					}
					return nil
				}
				if err := PublishSite(PublishOptions{
					SiteDir: site, NoBuild: true, commandRunner: runner,
					Host: "example.invalid", HostSet: true, Path: target, PathSet: true, Mode: mode, ModeSet: true,
				}); err != nil {
					t.Fatal(err)
				}
				checkMode(target, access)
				checkMode(filepath.Join(target, "nested"), access)
				checkMode(filepath.Join(target, "nested", "page.gmi"), pageMode)
				checkMode(existing, pageMode)
				checkMode(filepath.Join(target, "restricted"), 0700)
				checkMode(filepath.Join(target, "restricted", "page.gmi"), 0600)
				checkMode(private, 0600)
				if readText(t, private) != "# Updated\n" {
					t.Fatal("private page was not replaced")
				}
			})
		}
	}
}

func TestInPlaceFailedGroupChangeDoesNotLeavePrivateDirectory(t *testing.T) {
	target := t.TempDir()
	script := "set -eu\ntarget=" + posixSingleQuote(target) + "\nchgrp() { echo group-change-failed; return 1; }\n" +
		servingPermissions(publishTree{dirs: []string{"new"}}, true)
	if out, err := runSwapScript(t, script); err == nil || !strings.Contains(string(out), "group-change-failed") {
		t.Fatalf("expected group change failure, got %v, %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(target, "new")); !os.IsNotExist(err) {
		t.Fatalf("failed installation left a directory: %v", err)
	}
}

func TestInPlaceRequiresExistingSite(t *testing.T) {
	target := filepath.Join(t.TempDir(), "missing")
	plan, err := makePublishPlan("", publishTarget{Path: target, Mode: publishModeInPlace}, false)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runSwapScript(t, plan.commands[0].Stdin); err == nil || !strings.Contains(string(out), "existing writable directory") {
		t.Fatalf("expected missing web root to be refused, got %v, %s", err, out)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("created a web root during in-place publishing: %v", err)
	}
}
