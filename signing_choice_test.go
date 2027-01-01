package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInteractiveSigningUsesDisplayedFingerprint(t *testing.T) {
	site := copyFixtureSite(t, filepath.Join("testdata", "sites", "sample"))
	tool, primary := configurePublishSigning(t, site)

	// Derive expected fingerprints from key creation, independently of the menu.
	create := func(operation, target, usage string) string {
		t.Helper()
		cmd := exec.Command("gpg", "--batch", "--pinentry-mode", "loopback", "--passphrase", "",
			"--status-fd", "1", operation, target, "ed25519", usage, "1d")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", operation, err, out)
		}
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 4 && fields[1] == "KEY_CREATED" && fullFingerprintRE.MatchString(fields[3]) {
				return fields[3]
			}
		}
		t.Fatalf("missing KEY_CREATED fingerprint: %s", out)
		return ""
	}
	sub := create("--quick-add-key", primary, "sign")
	cert := create("--quick-generate-key", "Cert Only <cert@example.invalid>", "cert")
	certSub := create("--quick-add-key", cert, "sign")
	want := map[string]string{primary: "", sub: primary, certSub: cert}
	keys, err := listGPGSecretKeys()
	if err != nil {
		t.Fatal(err)
	}
	for i, key := range keys {
		fpr := key.Fingerprint
		parent, ok := want[fpr]
		if !ok {
			t.Fatalf("unexpected or duplicate signing choice %s", fpr)
		}
		delete(want, fpr)
		var out, stderr strings.Builder
		input := strings.NewReader(fmt.Sprintf("%d\n", i+1))
		if code := RunWithIO([]string{"build", "--sign", "--attest", tool, site}, input, &out, &stderr, true); code != 0 {
			t.Fatalf("build with %s: exit %d, %s", fpr, code, stderr.String())
		}
		label := fpr
		if parent != "" {
			label += " (subkey of primary " + parent + ")"
		}
		if !strings.Contains(stderr.String(), fmt.Sprintf("%d) %s", i+1, label)) ||
			!strings.Contains(stderr.String(), "Signing with "+label) {
			t.Errorf("missing choice or confirmation for %s: %s", label, stderr.String())
		}
		for _, name := range []string{"article-1.html", "article-2.html", "article-3.html", "reference.html"} {
			page := filepath.Join(site, "public", name)
			result, err := exec.Command(tool, "verify", "--trusted", fpr, page).CombinedOutput()
			if err != nil || !strings.Contains(string(result), "SIGNER: "+fpr+"\n") {
				t.Fatalf("%s: expected signer %s, got %v %s", name, fpr, err, result)
			}
			if parent != "" {
				result, err = exec.Command(tool, "verify", "--trusted", parent, page).CombinedOutput()
				if err == nil || !strings.Contains(string(result), "signer fingerprint did not match") {
					t.Fatalf("%s: expected mismatch for primary %s, got %v %s", name, parent, err, result)
				}
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing signing choices: %v", want)
	}
}
