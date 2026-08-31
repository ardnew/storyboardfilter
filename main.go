package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	_ "embed"
)

//go:embed VERSION
var version string

const usageHelp = `%[1]s version %[2]s

USAGE:

  %[1]s [--revert XPATH] [--revert-from FILE] [--no-defaults] [--reorder] INPUT[,URL][@REV][:OUTPUT]
  %[1]s [--help[=TOPIC]]

  Storyboard input/output argument syntax:

    INPUT           path to a storyboard in a local SVN working copy;
                    or "-"/"stdin" to read from standard input (requires URL)

    ,URL            [optional] SVN URL or local path (resolved via "svn info");
                    omit the comma entirely when not needed

    @REV            [optional] SVN numeric revision, "HEAD" (default), or "BASE";
                    omit the "@" entirely when not needed

    :OUTPUT         [optional] output destination:
                      "path/to/file"       write to this file (creates missing dirs)
                      "path/to/dir/"       write to this directory, keeping INPUT basename
                                           (or URL basename when INPUT is stdin)
                      "path/to/existing/"  same as above for an existing directory
                      "-" or "stdout"      write to standard output
                      (empty)              if INPUT is stdin, write to stdout;
                                           else, backup and overwrite the INPUT file


FLAGS:

  --help[=TOPIC]      show help for usage (default), xpath, examples, defaults, or all
  --revert XPATH      XPath selecting nodes or attributes to revert;
                      may be repeated
  --revert-from FILE  file of XPath revert rules, one per line;
                      blank lines and "# <comments>" are ignored;
                      may be repeated
  --no-defaults       do not use the embedded revert rules shown by --help=defaults
  --reorder           reorder elements in the output to match baseline document order


  Run "%[1]s --help=TOPIC" for detailed help on available TOPIC:

    usage     ← You are here
    xpath       How to use XPath rules to select what is reverted to baseline
    examples    Practical command-line examples for a variety of use cases
    defaults    Default XPath rules always applied unless --no-defaults given
    all         Show all help topics

`

const xpathHelp = `XPATH RULES:

  Rules use libxml2 XPath 1.0 syntax and are evaluated against the modified
  storyboard. Each match is located in the SVN baseline by its Xcode identity
  (@id or @sceneID, with @key/position used for structural descendants), then
  reverted from the baseline. A matched node added only in the modified file is
  removed. A baseline-only node cannot be selected from the modified file and
  is therefore not restored.


  Common XPath syntax:
    //point                         elements named point anywhere in the document
    /document/scenes                an exact path from the document root
    //rect[@key="frame"]            rect elements whose key attribute is frame
    //*[@id="abc-123"]              any element with a particular id
    //document/@toolsVersion        the toolsVersion attribute on document elements
    //@*                            every attribute in the document
    (//document|//plugIn)/@version  a union selecting version attributes on either element
    //constraint[1]                 the first constraint child in each matching context


  Quote XPath arguments at the shell so characters such as *, |, [, ], and
  quotes reach storyboardfilter unchanged.

  Embedded default rules are used unless --no-defaults is given.
  Repeated --revert rules and rules loaded from every --revert-from file are
  combined and applied in order. The same rule set is used for each INPUT when
  multiple positional inputs are supplied.


  Revert scope: element nodes versus attribute nodes

    The final part of an XPath determines the kind of node selected and therefore
    the scope reverted:

      --revert '//point[@key="canvasLocation"]'
        Selects an element node. The complete point element is replaced recursively
        from the baseline, reverting x, y, every other attribute, child content,
        and attribute order.

      --revert '//point[@key="canvasLocation"]/@x'
        Selects an attribute node. Only x is restored from the baseline; changes to
        y and sibling attributes remain. The element's attribute order is normalized
        to baseline order after the attribute is restored.

    Select elements when every change inside them is generated noise. Select
    attributes for a surgical revert that preserves other edits to the same element.
    Nodes not selected by any rule retain their modified values.

`

const examplesHelp = `EXAMPLES:

  # Apply the embedded defaults against HEAD, back up Main.storyboard with a
  # timestamp, and replace it with the filtered result.
  storyboardfilter Main.storyboard

  # Revert only x and y on frame rects while preserving width and height changes.
  storyboardfilter --no-defaults \
    --revert '//rect[@key="frame"]/@x' \
    --revert '//rect[@key="frame"]/@y' Main.storyboard

  # Revert complete frame and canvas-location elements, including all attributes.
  storyboardfilter --revert '//rect[@key="frame"]' \
    --revert '//point[@key="canvasLocation"]' Main.storyboard

  # Revert selected document/plugin metadata attributes with one XPath union.
  storyboardfilter --revert \
    '(//document|//plugIn)/@*[name()="version" or name()="toolsVersion"]' \
    Main.storyboard

  # Load additional rules from files (one XPath per line; comments begin with #).
  storyboardfilter --revert-from layout.xpath --revert-from metadata.xpath \
    Main.storyboard

  # Compare with SVN revision 1234 and write to a file or directory instead of
  # overwriting the input. Missing output directories are created.
  storyboardfilter Main.storyboard@1234:clean/Main.storyboard
  storyboardfilter Main.storyboard@1234:clean/

  # Process multiple working-copy files with the same rules in one invocation.
  storyboardfilter Main.storyboard Settings.storyboard

  # Use an explicit repository URL, restore baseline sibling-element order, and
  # write the result to stdout.
  storyboardfilter --reorder \
    'Main.storyboard,https://svn.example.com/project/Main.storyboard@BASE:-'

  # Read modified XML from stdin. An SVN URL is required; output defaults to stdout.
  storyboardfilter --revert-from revert-rules.xpath \
    '-,https://svn.example.com/project/Main.storyboard@HEAD' < Main.storyboard

`

//go:embed defaults.ignore
var defaultIgnore string

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(value string) error {
	if value == "" {
		return errors.New("value cannot be empty")
	}
	*s = append(*s, value)
	return nil
}

type helpTopicFlag struct {
	set   bool
	topic string
}

func (h *helpTopicFlag) String() string {
	return h.topic
}

func (h *helpTopicFlag) Set(value string) error {
	h.set = true
	if value == "true" || value == "" {
		h.topic = "usage"
	} else {
		h.topic = strings.ToLower(value)
	}
	return nil
}

// IsBoolFlag lets --help omit its value while still accepting --help=TOPIC.
func (*helpTopicFlag) IsBoolFlag() bool {
	return true
}

func printHelp(w io.Writer, program, topic string) error {
	switch topic {
	case "", "usage":
		fmt.Fprintf(w, usageHelp, program, version)
	case "xpath":
		fmt.Fprint(w, xpathHelp)
	case "examples":
		fmt.Fprint(w, examplesHelp)
	case "defaults":
		fmt.Fprint(w, strings.TrimSpace(defaultIgnore))
	case "all":
		fmt.Fprintf(w, usageHelp, program, version)
		fmt.Fprint(w, "\n"+xpathHelp, "\n"+examplesHelp)
		fmt.Fprintf(w, "\n"+"DEFAULTS:\n\n  %s\n",
			strings.ReplaceAll(strings.TrimSpace(defaultIgnore), "\n", "\n  "),
		)
	default:
		return fmt.Errorf("unknown help topic %q (choose usage, xpath, examples, defaults, or all)", topic)
	}
	return nil
}

// inputSpec holds the parsed positional argument.
type inputSpec struct {
	input  string // local path or "" for stdin
	url    string // SVN URL, local path, or ""
	rev    string // SVN revision; default "HEAD"
	output string // output path, "stdout"/"-", or ""
}

func parseInputSpec(arg string) (inputSpec, error) {
	spec := inputSpec{rev: "HEAD"}

	// Split off :OUTPUT first (last ":" that is not part of a URL scheme).
	// A URL scheme looks like "scheme://" — we want the last ":" that is
	// preceded by a path character, not by a letter run followed by "//".
	if idx := lastOutputColon(arg); idx >= 0 {
		spec.output = arg[idx+1:]
		arg = arg[:idx]
	}

	// Split off @REV (last "@").
	if idx := strings.LastIndex(arg, "@"); idx >= 0 {
		spec.rev = arg[idx+1:]
		if spec.rev == "" {
			spec.rev = "HEAD"
		}
		arg = arg[:idx]
	}

	// Split INPUT,URL on the first ",".
	if idx := strings.Index(arg, ","); idx >= 0 {
		spec.url = arg[idx+1:]
		arg = arg[:idx]
	}

	spec.input = arg
	return spec, nil
}

// lastOutputColon returns the index of the colon that separates :OUTPUT from
// the rest of the argument, or -1 if there is none. It skips colons that are
// part of URL schemes (e.g. "http://").
func lastOutputColon(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] != ':' {
			continue
		}
		// A URL scheme colon is followed immediately by "//".
		if i+2 < len(s) && s[i+1] == '/' && s[i+2] == '/' {
			continue
		}
		return i
	}
	return -1
}

func isStdin(input string) bool {
	return input == "-" || strings.EqualFold(input, "stdin")
}

func isStdout(output string) bool {
	return output == "-" || strings.EqualFold(output, "stdout")
}

// resolveURL returns the fully-qualified SVN URL for the given value.
// If value already looks like an absolute URL (contains "://") it is returned
// as-is. Otherwise it is treated as a local path and queried via "svn info".
func resolveURL(value string) (string, error) {
	if strings.Contains(value, "://") {
		return value, nil
	}
	out, err := exec.Command("svn", "info", "--show-item", "url", value).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("svn info for %q failed: %w: %s", value, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func main() {
	var revertXPaths stringSliceFlag
	var rulesetFiles stringSliceFlag
	var help helpTopicFlag
	var reorder, noDefaults bool

	var revertRules []string
	for _, s := range strings.Split(strings.ReplaceAll(defaultIgnore, "\r\n", "\n"), "\n") {
		s = strings.TrimSpace(s)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		revertRules = append(revertRules, s)
	}

	fs := flag.NewFlagSet(filepath.Base(os.Args[0]), flag.ContinueOnError)
	fs.Var(&help, "help", "show help for an optional topic")
	fs.Var(&revertXPaths, "revert", "XPath selecting nodes or attributes to revert; may be repeated")
	fs.Var(&rulesetFiles, "revert-from", "file of XPath revert rules, one per line; may be repeated")
	fs.BoolVar(&noDefaults, "no-defaults", false, "do not use the embedded revert rules")
	fs.BoolVar(&reorder, "reorder", false, "reorder elements in the output to match baseline document order")
	fs.Usage = func() {
		_ = printHelp(os.Stderr, fs.Name(), "usage")
	}

	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if help.set {
		if err := printHelp(os.Stdout, fs.Name(), help.topic); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(2)
		}
		return
	}

	args := fs.Args()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "error: missing INPUT argument")
		fs.Usage()
		os.Exit(2)
	}

	if noDefaults {
		revertRules = nil
	}
	revertRules = append(revertRules, revertXPaths...)

	ignoreXPaths, err := loadXPaths(revertRules, []string(rulesetFiles))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		fs.Usage()
		os.Exit(2)
	}

	for _, arg := range args {
		spec, parseErr := parseInputSpec(arg)
		if parseErr != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", parseErr)
			fs.Usage()
			os.Exit(2)
		}

		if isStdin(spec.input) && spec.url == "" {
			fmt.Fprintln(os.Stderr, "error: URL is required when INPUT is stdin")
			fs.Usage()
			os.Exit(2)
		}

		if err := processSpec(spec, ignoreXPaths, reorder); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	}
}

func loadXPaths(cliXPaths, xpathFiles []string) ([]string, error) {
	var all []string
	all = append(all, cliXPaths...)

	for _, f := range xpathFiles {
		lines, err := readXPathFile(f)
		if err != nil {
			return nil, err
		}
		all = append(all, lines...)
	}

	return all, nil
}

func readXPathFile(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening xpath file %q: %w", path, err)
	}
	defer file.Close()

	var lines []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading xpath file %q: %w", path, err)
	}
	return lines, nil
}

// backupTimestamp is set once per invocation so all backups share the same suffix.
var backupTimestamp = time.Now().Format("20060102-150405")

// writeOutput resolves the output destination and writes the cleaned content.
func writeOutput(spec inputSpec, content []byte) error {
	// Case 1: explicit stdout.
	if isStdout(spec.output) {
		_, err := os.Stdout.Write(content)
		return err
	}

	// Case 2: no output specified.
	if spec.output == "" {
		if isStdin(spec.input) {
			// stdin → stdout
			_, err := os.Stdout.Write(content)
			return err
		}
		// overwrite INPUT with backup
		return backupAndOverwrite(spec.input, content)
	}

	// Case 3: output ends with "/" → treat as directory.
	// Case 4: output is an existing directory.
	outputIsDir := strings.HasSuffix(spec.output, "/") || strings.HasSuffix(spec.output, string(os.PathSeparator))
	if !outputIsDir {
		fi, statErr := os.Stat(spec.output)
		outputIsDir = statErr == nil && fi.IsDir()
	}

	if outputIsDir {
		base := inputBasename(spec)
		dest := filepath.Join(strings.TrimRight(spec.output, "/"+string(os.PathSeparator)), base)
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return fmt.Errorf("creating output directory: %w", err)
		}
		return os.WriteFile(dest, content, 0o644)
	}

	// Case 5: explicit file path.
	if err := os.MkdirAll(filepath.Dir(spec.output), 0o755); err != nil {
		return fmt.Errorf("creating output directory: %w", err)
	}
	return os.WriteFile(spec.output, content, 0o644)
}

// inputBasename returns the base filename to use when writing to a directory.
func inputBasename(spec inputSpec) string {
	if !isStdin(spec.input) {
		return filepath.Base(spec.input)
	}
	if spec.url != "" {
		u := strings.TrimRight(spec.url, "/")
		if idx := strings.LastIndexAny(u, "/\\"); idx >= 0 {
			return u[idx+1:]
		}
		return u
	}
	return "output.storyboard"
}

// backupAndOverwrite renames INPUT to INPUT.<timestamp> then writes content to INPUT.
func backupAndOverwrite(path string, content []byte) error {
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	backupPath := base + "." + backupTimestamp + ext
	if err := os.Rename(path, backupPath); err != nil {
		return fmt.Errorf("backing up %q to %q: %w", path, backupPath, err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return fmt.Errorf("writing cleaned output to %q: %w", path, err)
	}
	return nil
}

// processSpec fetches the baseline from SVN, writes both versions to temp
// files, calls the XML semantic revert via CGo, then writes the cleaned result.
func processSpec(spec inputSpec, ignoreXPaths []string, reorder bool) error {
	// Determine the SVN target for svn cat.
	svnTarget := spec.url
	if svnTarget == "" {
		svnTarget = spec.input
	}

	// Resolve local path to a fully-qualified SVN URL if needed.
	resolvedURL, err := resolveURL(svnTarget)
	if err != nil {
		return err
	}

	// Read the modified storyboard content.
	var modifiedBytes []byte
	if isStdin(spec.input) {
		modifiedBytes, err = io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("reading stdin: %w", err)
		}
	} else {
		modifiedBytes, err = os.ReadFile(spec.input)
		if err != nil {
			return fmt.Errorf("reading %q: %w", spec.input, err)
		}
	}

	// Fetch baseline from SVN.
	originalBytes, err := svnCat(resolvedURL, spec.rev)
	if err != nil {
		return err
	}

	// Write both versions to temp files for the C diff library.
	origFile, err := os.CreateTemp("", "storyboard-orig-*.storyboard")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	defer os.Remove(origFile.Name())
	if _, err := origFile.Write(originalBytes); err != nil {
		origFile.Close()
		return fmt.Errorf("writing temp file: %w", err)
	}
	origFile.Close()

	modFile, err := os.CreateTemp("", "storyboard-mod-*.storyboard")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	defer os.Remove(modFile.Name())
	if _, err := modFile.Write(modifiedBytes); err != nil {
		modFile.Close()
		return fmt.Errorf("writing temp file: %w", err)
	}
	modFile.Close()

	cleaned, err := revertStoryboard(origFile.Name(), modFile.Name(), ignoreXPaths, reorder)
	if err != nil {
		return err
	}
	return writeOutput(spec, cleaned)
}

func svnCat(path string, revision string) ([]byte, error) {
	cmd := exec.Command("svn", "cat", "-r", revision, path)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("svn cat for %q at revision %q failed: %w: %s", path, revision, err, strings.TrimSpace(string(output)))
	}
	return output, nil
}
