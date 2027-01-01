package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/term"
)

const (
	Version = "0.1.0"
	Profile = "smol/static-nojs-v1"
)

type usageError struct {
	msg string
}

func (e usageError) Error() string {
	return e.msg
}

func main() {
	os.Exit(RunWithIO(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, isTerminal(os.Stdin)))
}

func Run(args []string, stdout, stderr io.Writer) int {
	return RunWithIO(args, strings.NewReader(""), stdout, stderr, false)
}

func RunWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer, interactive bool) int {
	if len(args) == 0 || helpFlag(args[0]) || args[0] == "help" {
		printHelp(stdout, "")
		return 0
	}

	var err error
	switch args[0] {
	case "init":
		err = commandInit(args[1:])
	case "new":
		err = commandNew(args[1:])
	case "build":
		err = commandBuildWithIO(args[1:], stdin, stdout, stderr, interactive)
	case "check":
		err = commandCheck(args[1:], stdout)
	case "publish":
		err = commandPublishWithIO(args[1:], stdin, stdout, stderr, interactive)
	default:
		fmt.Fprintf(stderr, "error: unknown command: %s\n", args[0])
		return 2
	}

	if err == nil {
		return 0
	}
	if err == flag.ErrHelp {
		printHelp(stdout, args[0])
		return 0
	}
	fmt.Fprintf(stderr, "error: %s\n", err)
	if _, ok := err.(usageError); ok {
		return 2
	}
	return 1
}

func helpFlag(arg string) bool {
	return arg == "-h" || arg == "--help"
}

func parseCommandFlags(fs *flag.FlagSet, args []string) error {
	err := fs.Parse(args)
	if err == nil || err == flag.ErrHelp {
		return err
	}
	return usageError{formatFlagParseError(err, args)}
}

func commandInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	starter := fs.String("starter", starterDefault, "starter name")
	if err := parseCommandFlags(fs, args); err != nil {
		return err
	}
	if !isValidStarter(*starter) {
		return usageError{"unknown starter: " + *starter + " (valid: " + validStarterList() + ")"}
	}
	if fs.NArg() > 1 {
		return usageError{"usage: smol init [--starter " + validStarterList() + "] [DIR]"}
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	return InitSiteWithStarter(dir, *starter)
}

func commandNew(args []string) error {
	if len(args) < 1 {
		return usageError{"missing content kind"}
	}
	if helpFlag(args[0]) || (len(args) > 1 && (args[0] == "page" || args[0] == "post") && helpFlag(args[1])) {
		return flag.ErrHelp
	}
	if len(args) < 2 {
		return usageError{"missing slug"}
	}
	if len(args) < 3 {
		return usageError{"missing title"}
	}
	kind := args[0]
	if kind != "page" && kind != "post" {
		return usageError{"unknown content kind: " + kind}
	}
	title := strings.Join(args[2:], " ")
	siteDir, err := os.Getwd()
	if err != nil {
		return err
	}
	return NewContent(siteDir, kind, args[1], title)
}

func commandBuild(args []string, stdout io.Writer) error {
	return commandBuildWithIO(args, strings.NewReader(""), stdout, io.Discard, false)
}

func commandBuildWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer, interactive bool) error {
	if flagsAppearAfterPositionals(args, "out", "sign-key", "attest", "attested-html") {
		return usageError{"options must appear before positional arguments"}
	}

	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	out := fs.String("out", "public", "output directory")
	sign := fs.Bool("sign", false, "interactively choose a signing key")
	signKey := fs.String("sign-key", "", "signing key fingerprint")
	attest := fs.String("attest", "", "attest signer binary")
	attestedHTML := fs.String("attested-html", "", "attested-html signer binary alias")
	unsigned := fs.Bool("unsigned", false, "build unsigned HTML even when sign_key is configured")
	force := fs.Bool("force", false, "remove output directory before build")
	if err := parseCommandFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return usageError{"usage: smol build [options] [SITE_DIR]"}
	}
	siteDir := "."
	if fs.NArg() == 1 {
		siteDir = fs.Arg(0)
	}
	attestPath := *attest
	if attestPath == "" {
		attestPath = *attestedHTML
	}
	signingIntent, err := classifyCLISigning(*unsigned, *sign, *signKey, flagWasSupplied(args, "sign-key"))
	if err != nil {
		return err
	}
	if err := preflightBuild(BuildOptions{
		SiteDir:       siteDir,
		OutDir:        *out,
		SignKey:       signingIntent.key,
		SignKeySource: signingIntent.source,
		Unsigned:      *unsigned,
		Force:         *force,
	}, signingIntent.intent == signingIntentInteractive); err != nil {
		return err
	}
	signing, err := resolveCLISigning(signingIntent, cliSigningOptions{
		Stdin:       stdin,
		Stderr:      stderr,
		Interactive: interactive,
	})
	if err != nil {
		return err
	}
	return BuildSite(BuildOptions{
		SiteDir:       siteDir,
		OutDir:        *out,
		SignKey:       signing.Key,
		AttestPath:    attestPath,
		Unsigned:      *unsigned,
		Force:         *force,
		Stdout:        stdout,
		SignKeySource: signing.Source,
	})
}

func commandCheck(args []string, stdout io.Writer) error {
	if flagsAppearAfterPositionals(args, "mode") {
		return usageError{"options must appear before positional arguments"}
	}

	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	mode := fs.String("mode", checkModeDefault, "check mode")
	if err := parseCommandFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageError{"usage: smol check [--mode xhtml5|flat-gemini-v1] PATH"}
	}
	if _, err := normalizeCheckMode(*mode); err != nil {
		return usageError{err.Error()}
	}
	return CheckPath(CheckOptions{
		Path:   fs.Arg(0),
		Mode:   *mode,
		Stdout: stdout,
	})
}

func commandPublish(args []string, stdout io.Writer) error {
	return commandPublishWithIO(args, strings.NewReader(""), stdout, io.Discard, false)
}

var runPublishSite = PublishSite

func commandPublishWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer, interactive bool) error {
	if flagsAppearAfterPositionals(args, "out", "sign-key", "host", "user", "port", "path", "mode", "identity-file", "known-hosts-file", "host-key-fingerprint", "attest") {
		return usageError{"options must appear before positional arguments"}
	}

	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	out := fs.String("out", "public", "output directory")
	noBuild := fs.Bool("no-build", false, "publish existing output without building")
	attestPath := fs.String("attest", "", "attest signer/verifier binary")
	sign := fs.Bool("sign", false, "interactively choose a signing key")
	signKey := fs.String("sign-key", "", "signing key fingerprint")
	unsigned := fs.Bool("unsigned", false, "build unsigned output even when sign_key is configured")
	host := fs.String("host", "", "SSH host override")
	user := fs.String("user", "", "SSH user override")
	port := fs.Int("port", 0, "SSH port override")
	path := fs.String("path", "", "remote publish path override")
	mode := fs.String("mode", "", "publish mode override: swap or in-place")
	identityFile := fs.String("identity-file", "", "local SSH identity file")
	knownHostsFile := fs.String("known-hosts-file", "", "pinned SSH known_hosts file")
	hostKeyFingerprint := fs.String("host-key-fingerprint", "", "pinned SHA256 SSH host-key fingerprint")
	dryRun := fs.Bool("dry-run", false, "print publish steps without building or connecting")
	checkSSH := fs.Bool("check-ssh", false, "check SSH access and remote permissions without building or uploading")
	if err := parseCommandFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return usageError{"usage: smol publish [options] [SITE_DIR]"}
	}
	if *checkSSH && *dryRun {
		return usageError{"--check-ssh cannot be combined with --dry-run"}
	}
	if *checkSSH {
		*noBuild = true
	}
	siteDir := "."
	if fs.NArg() == 1 {
		siteDir = fs.Arg(0)
	}
	signKeySupplied := flagWasSupplied(args, "sign-key")
	signingIntent, err := classifyCLISigning(*unsigned, *sign, *signKey, signKeySupplied)
	if err != nil {
		return err
	}
	if *noBuild && signingIntent.activeSigning() {
		return usageError{"--no-build skips the build phase, so signing cannot run; remove --no-build to build and sign, or drop --sign/--sign-key to publish existing output"}
	}
	preflightOpts := PublishOptions{
		SiteDir:               siteDir,
		OutDir:                *out,
		NoBuild:               *noBuild,
		SignKey:               signingIntent.key,
		Unsigned:              *unsigned,
		DryRun:                *dryRun,
		CheckSSH:              *checkSSH,
		Mode:                  *mode,
		ModeSet:               flagWasSupplied(args, "mode"),
		IdentityFile:          *identityFile,
		KnownHostsFile:        *knownHostsFile,
		HostKeyFingerprint:    *hostKeyFingerprint,
		IdentityFileSet:       flagWasSupplied(args, "identity-file"),
		KnownHostsFileSet:     flagWasSupplied(args, "known-hosts-file"),
		HostKeyFingerprintSet: flagWasSupplied(args, "host-key-fingerprint"),
		Host:                  *host,
		User:                  *user,
		Port:                  *port,
		Path:                  *path,
		HostSet:               flagWasSupplied(args, "host"),
		UserSet:               flagWasSupplied(args, "user"),
		PortSet:               flagWasSupplied(args, "port"),
		PathSet:               flagWasSupplied(args, "path"),
		SignKeySource:         signingIntent.source,
	}
	if err := preflightPublish(preflightOpts, signingIntent.intent == signingIntentInteractive); err != nil {
		return err
	}
	signing, err := resolveCLISigning(signingIntent, cliSigningOptions{
		Stdin:       stdin,
		Stderr:      stderr,
		Interactive: interactive,
		DryRun:      *dryRun,
	})
	if err != nil {
		return err
	}
	err = runPublishSite(PublishOptions{
		AttestPath:            *attestPath,
		SiteDir:               siteDir,
		OutDir:                *out,
		NoBuild:               *noBuild,
		SignKey:               signing.Key,
		Unsigned:              *unsigned,
		DryRun:                *dryRun,
		CheckSSH:              *checkSSH,
		Mode:                  *mode,
		ModeSet:               flagWasSupplied(args, "mode"),
		IdentityFile:          *identityFile,
		KnownHostsFile:        *knownHostsFile,
		HostKeyFingerprint:    *hostKeyFingerprint,
		IdentityFileSet:       flagWasSupplied(args, "identity-file"),
		KnownHostsFileSet:     flagWasSupplied(args, "known-hosts-file"),
		HostKeyFingerprintSet: flagWasSupplied(args, "host-key-fingerprint"),
		Host:                  *host,
		User:                  *user,
		Port:                  *port,
		Path:                  *path,
		HostSet:               flagWasSupplied(args, "host"),
		UserSet:               flagWasSupplied(args, "user"),
		PortSet:               flagWasSupplied(args, "port"),
		PathSet:               flagWasSupplied(args, "path"),
		Stdout:                stdout,
		SignKeySource:         signing.Source,
	})
	if err == nil && *dryRun {
		switch signingIntent.intent {
		case signingIntentInteractive:
			fmt.Fprintln(stdout, "dry-run: signing key would be resolved on a real run")
		case signingIntentExplicit:
			fmt.Fprintf(stdout, "dry-run: would sign with key %s\n", signingIntent.key)
		}
	}
	return err
}

type cliSigningOptions struct {
	Stdin       io.Reader
	Stderr      io.Writer
	Interactive bool
	DryRun      bool
}

type cliSigningResolution struct {
	Key string
	// Source is true when CLI input made an explicit signing decision. It also
	// covers declined interactive signing, where Key is empty but smol.json
	// sign_key fallback must be bypassed.
	Source bool
}

type signingIntentKind int

const (
	signingIntentNone signingIntentKind = iota
	signingIntentUnsigned
	signingIntentExplicit
	signingIntentInteractive
)

type cliSigningIntent struct {
	intent signingIntentKind
	key    string
	source bool
}

func (i cliSigningIntent) activeSigning() bool {
	return i.intent == signingIntentExplicit || i.intent == signingIntentInteractive
}

func classifyCLISigning(unsigned, sign bool, signKey string, signKeySupplied bool) (cliSigningIntent, error) {
	if unsigned {
		return cliSigningIntent{intent: signingIntentUnsigned}, nil
	}
	if sign && signKeySupplied {
		return cliSigningIntent{}, usageError{"--sign and --sign-key cannot be used together"}
	}
	if signKeySupplied {
		key := strings.TrimSpace(signKey)
		if key == "" {
			return cliSigningIntent{}, usageError{"--sign-key requires a non-empty key"}
		}
		return cliSigningIntent{intent: signingIntentExplicit, key: key, source: true}, nil
	}
	if sign {
		return cliSigningIntent{intent: signingIntentInteractive, source: true}, nil
	}
	return cliSigningIntent{}, nil
}

func resolveCLISigning(intent cliSigningIntent, opts cliSigningOptions) (cliSigningResolution, error) {
	switch intent.intent {
	case signingIntentUnsigned, signingIntentNone:
		return cliSigningResolution{}, nil
	case signingIntentExplicit:
		return cliSigningResolution{Key: intent.key, Source: true}, nil
	case signingIntentInteractive:
		if opts.DryRun {
			if err := probeInteractiveSigning(opts.Interactive); err != nil {
				return cliSigningResolution{}, err
			}
			return cliSigningResolution{Source: true}, nil
		}
		key, err := promptSigningKey(opts.Stdin, opts.Stderr, opts.Interactive)
		return cliSigningResolution{Key: key, Source: true}, err
	default:
		return cliSigningResolution{Source: true}, nil
	}
}

func probeInteractiveSigning(interactive bool) error {
	if !interactive {
		return fmt.Errorf("interactive signing requires a terminal; use --sign-key KEY or run from a terminal")
	}
	keys, err := listSecretKeys()
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return fmt.Errorf("no usable GPG signing keys found")
	}
	return nil
}

func preflightBuild(opts BuildOptions, requireSigningCompatible bool) error {
	if opts.SiteDir == "" {
		opts.SiteDir = "."
	}
	if opts.OutDir == "" {
		opts.OutDir = "public"
	}
	siteDir, err := filepath.Abs(opts.SiteDir)
	if err != nil {
		return err
	}
	siteCfg, err := LoadSiteConfig(siteDir)
	if err != nil {
		return err
	}
	signKey := opts.SignKey
	if opts.Unsigned {
		signKey = ""
		requireSigningCompatible = false
	} else if signKey == "" && !opts.SignKeySource {
		signKey = siteCfg.SignKey
	}
	if (requireSigningCompatible || signKey != "") && siteCfg.OutputMode == outputModeFlatGemini {
		return fmt.Errorf("signing is not supported for flat-gemini-v1")
	}
	if opts.Force {
		if err := validateForceOutputDir(siteDir, resolveOutputDir(siteDir, opts.OutDir)); err != nil {
			return err
		}
	}
	return nil
}

func preflightPublish(opts PublishOptions, requireSigningCompatible bool) error {
	if opts.SiteDir == "" {
		opts.SiteDir = "."
	}
	if opts.OutDir == "" {
		opts.OutDir = "public"
	}
	if opts.NoBuild && opts.SignKey != "" && !opts.Unsigned {
		return fmt.Errorf("--no-build skips the build phase, so signing cannot run")
	}
	siteDir, err := filepath.Abs(opts.SiteDir)
	if err != nil {
		return err
	}
	siteCfg, err := LoadSiteConfig(siteDir)
	if err != nil {
		return err
	}
	if _, err := publishTargetFromConfig(siteCfg.Publish, opts); err != nil {
		return err
	}
	outDir := resolveOutputDir(siteDir, opts.OutDir)
	if opts.NoBuild {
		if opts.DryRun {
			if err := validatePublishOutputDir(outDir); err != nil {
				return err
			}
		}
		return nil
	}
	return preflightBuild(BuildOptions{
		SiteDir:       siteDir,
		OutDir:        opts.OutDir,
		SignKey:       opts.SignKey,
		SignKeySource: opts.SignKeySource,
		Unsigned:      opts.Unsigned,
		Force:         true,
	}, requireSigningCompatible)
}

func promptSigningKey(stdin io.Reader, stderr io.Writer, interactive bool) (string, error) {
	if !interactive {
		return "", fmt.Errorf("interactive signing requires a terminal; use --sign-key KEY or run from a terminal")
	}
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	if stderr == nil {
		stderr = io.Discard
	}
	keys, err := listSecretKeys()
	if err != nil {
		return "", err
	}
	if len(keys) == 0 {
		return "", fmt.Errorf("no usable GPG signing keys found")
	}
	selectKey := func(key gpgSecretKey) string {
		fmt.Fprintf(stderr, "Signing with %s\n", formatGPGSecretKey(key))
		// Force this exact signer, even if GPG would prefer another subkey.
		return key.Fingerprint + "!"
	}
	if len(keys) == 1 {
		return selectKey(keys[0]), nil
	}
	reader := bufio.NewReader(stdin)
	fmt.Fprintln(stderr, "Select a signing key:")
	for i, key := range keys {
		fmt.Fprintf(stderr, "  %d) %s\n", i+1, formatGPGSecretKey(key))
	}
	fmt.Fprint(stderr, "Signing key number [blank/q for unsigned]: ")
	answer, err := readPromptLine(reader)
	if err != nil {
		return "", err
	}
	if isDeclineAnswer(answer) {
		return "", nil
	}
	index, err := strconv.Atoi(answer)
	if err != nil || strconv.Itoa(index) != answer || index < 1 || index > len(keys) {
		return "", fmt.Errorf("invalid signing key selection: %q", answer)
	}
	return selectKey(keys[index-1]), nil
}

func readPromptLine(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadString('\n')
	if errors.Is(err, io.EOF) {
		return "", fmt.Errorf("input ended before signing key selection")
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func isDeclineAnswer(answer string) bool {
	switch strings.ToLower(answer) {
	case "", "n", "no", "q", "quit":
		return true
	default:
		return false
	}
}

func formatGPGSecretKey(key gpgSecretKey) string {
	label := key.Fingerprint
	if key.PrimaryFingerprint != "" && key.PrimaryFingerprint != key.Fingerprint {
		label += " (subkey of primary " + key.PrimaryFingerprint + ")"
	}
	if key.UID != "" {
		label += " " + key.UID
	}
	return label
}

func isTerminal(file *os.File) bool {
	return term.IsTerminal(int(file.Fd()))
}

func formatFlagParseError(err error, args []string) string {
	msg := err.Error()
	for _, prefix := range []string{
		"flag provided but not defined: -",
		"flag needs an argument: -",
	} {
		if !strings.HasPrefix(msg, prefix) {
			continue
		}
		name := strings.TrimPrefix(msg, prefix)
		if flagUsedWithDoubleDash(args, name) {
			return prefix + "-" + name
		}
	}
	return msg
}

func flagUsedWithDoubleDash(args []string, name string) bool {
	long := "--" + name
	for _, arg := range args {
		if eq := strings.IndexByte(arg, '='); eq >= 0 {
			arg = arg[:eq]
		}
		if arg == long {
			return true
		}
	}
	return false
}

func flagsAppearAfterPositionals(args []string, valueFlagNames ...string) bool {
	valueFlags := map[string]bool{}
	for _, name := range valueFlagNames {
		valueFlags["--"+name] = true
		valueFlags["-"+name] = true
	}
	seenPositional := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			seenPositional = true
			continue
		}
		if !seenPositional && strings.HasPrefix(arg, "-") {
			name := arg
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				name = name[:eq]
			}
			if valueFlags[name] && !strings.Contains(arg, "=") {
				i++
			}
			continue
		}
		if seenPositional && strings.HasPrefix(arg, "-") {
			return true
		}
		seenPositional = true
	}
	return false
}

func flagWasSupplied(args []string, name string) bool {
	long := "--" + name
	short := "-" + name
	prefixLong := long + "="
	prefixShort := short + "="
	for _, arg := range args {
		if arg == long || arg == short || strings.HasPrefix(arg, prefixLong) || strings.HasPrefix(arg, prefixShort) {
			return true
		}
	}
	return false
}

func printHelp(w io.Writer, command string) {
	commands := []struct{ name, usage, options string }{
		{"init", `  smol init [--starter default|classic-xhtml] [DIR]`, `Init options:
  --starter NAME            Starter: default or classic-xhtml. Default: default.`},
		{"new", `  smol new page SLUG TITLE
  smol new post SLUG TITLE`, ""},
		{"build", `  smol build [options] [SITE_DIR]`, `Build options:
  --out DIR                 Output directory. Default: public.
  --sign                    Interactively choose a signing key.
  --sign-key FINGERPRINT    Sign generated pages with attest/attested-html.
  --attest PATH             Path to attest signer binary. Default: auto-discover.
  --attested-html PATH      Backward-compatible signer binary alias.
  --unsigned                Build unsigned HTML even when sign_key is configured.
  --force                   Replace output after validation and signing.`},
		{"check", `  smol check [options] PATH`, `Check options:
  --mode MODE               Check mode: xhtml5 or flat-gemini-v1.
                            Default: xhtml5.`},
		{"publish", `  smol publish [options] [SITE_DIR]`, `Publish options:
  --out DIR                 Output directory. Default: public.
  --no-build                Publish existing output without building.
  --sign                    Interactively choose a signing key during the build phase.
  --sign-key FINGERPRINT    Full expected signing fingerprint; signs during build.
  --attest PATH             Path to attest signer/verifier. Default: auto-discover.
  --unsigned                Unsigned Gemini only; HTML publication requires signatures.
  --host HOST               SSH host override.
  --user USER               SSH user override.
  --port PORT               SSH port override.
  --path PATH               Remote publish path override.
  --mode MODE               Publish mode: swap (default) or in-place.
  --identity-file PATH      SSH identity override.
  --known-hosts-file PATH   Known-host file paired with a host-key fingerprint.
  --host-key-fingerprint FPR Pinned SHA256 SSH host-key fingerprint.
  --check-ssh               Check SSH access and permissions without uploading.
  --dry-run                 Print publish steps without building or connecting.`},
	}
	fmt.Fprintf(w, "smol %s\n\nUsage:\n", Version)
	for _, cmd := range commands {
		if command == "" || command == cmd.name {
			fmt.Fprintln(w, cmd.usage)
		}
	}
	if command == "" {
		fmt.Fprintln(w, "  smol help")
	}
	for _, cmd := range commands {
		if cmd.options != "" && (command == "" || command == cmd.name) {
			fmt.Fprintln(w)
			fmt.Fprintln(w, cmd.options)
		}
	}
	if command != "new" {
		fmt.Fprintln(w, "\nOptions must appear before positional arguments.")
	}
}
