package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const checkModeDefault = "xhtml5"

type CheckOptions struct {
	Path   string
	Mode   string
	Stdout io.Writer
}

func CheckPath(opts CheckOptions) error {
	mode, err := normalizeCheckMode(opts.Mode)
	if err != nil {
		return err
	}
	if opts.Path == "" {
		return fmt.Errorf("check path is required")
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	info, err := os.Stat(opts.Path)
	if err != nil {
		return err
	}

	checked := 0
	failed := 0
	var firstFailure error
	checkFile := func(path string) error {
		err := checkOneFile(path, mode)
		checked++
		if err != nil {
			failed++
			if firstFailure == nil {
				firstFailure = err
			}
			fmt.Fprintf(opts.Stdout, "fail: %s: %s\n", cleanSlash(path), err)
			return nil
		}
		fmt.Fprintf(opts.Stdout, "ok: %s\n", cleanSlash(path))
		return nil
	}

	if !info.IsDir() {
		if !isCheckableFile(opts.Path) {
			return fmt.Errorf("unsupported file extension: %s", opts.Path)
		}
		if err := checkFile(opts.Path); err != nil {
			return err
		}
	} else {
		// Stat follows a selected directory link, but WalkDir would otherwise
		// treat it as a leaf. Resolve only the root before walking.
		root, err := filepath.EvalSymlinks(opts.Path)
		if err != nil {
			return err
		}
		err = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				checked++
				failed++
				if firstFailure == nil {
					firstFailure = err
				}
				fmt.Fprintf(opts.Stdout, "fail: %s: %s\n", cleanSlash(path), err)
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			if !isCheckableFile(path) {
				return nil
			}
			return checkFile(path)
		})
		if err != nil {
			return err
		}
	}

	if checked == 0 {
		return fmt.Errorf("no checkable files found: %s", opts.Path)
	}
	if failed > 0 {
		return fmt.Errorf("%d file(s) failed check; first failure: %w", failed, firstFailure)
	}
	return nil
}

func normalizeCheckMode(mode string) (string, error) {
	if mode == "" || mode == checkModeDefault {
		return checkModeDefault, nil
	}
	if mode == outputModeFlatGemini {
		return mode, nil
	}
	return "", fmt.Errorf("invalid check mode: %s; use xhtml5 for either HTML routing layout, or flat-gemini-v1 for Gemini", mode)
}

func isCheckableFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm", ".xhtml", ".gmi":
		return true
	default:
		return false
	}
}

func checkOneFile(path, mode string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".gmi" {
		return ValidateGemtext(string(data))
	}
	if mode == outputModeFlatGemini {
		return fmt.Errorf("flat-gemini-v1 checks only .gmi files")
	}
	if err := CheckHTML(string(data)); err != nil {
		return err
	}
	return ValidateXHTMLDocument(string(data))
}

func CheckHTML(html string) error {
	if err := ValidateHTML(html); err != nil {
		return err
	}
	m, ok, err := ExtractManifest(html)
	if err != nil {
		return err
	}
	if ok {
		if err := compareDeclaredRegionHashes(m.Regions, html); err != nil {
			return err
		}
	}
	return nil
}
