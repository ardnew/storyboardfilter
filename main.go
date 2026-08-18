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

const usage = `usage: %s [--ignore XPATH] [--ignore-from FILE] [--reorder] INPUT[,URL][@REV][:OUTPUT]

  INPUT           path to a storyboard in a local SVN working copy, or "-"/"stdin"
                  to read from standard input (URL must be provided when using stdin)

  ,URL            optional SVN URL or local path (resolved via "svn info"); omit the
                  comma entirely when not needed

  @REV            optional SVN revision or keyword (e.g. HEAD, BASE); default HEAD;
                  omit the "@" entirely when not needed

  :OUTPUT         optional output destination:
                    path/to/file       write to this file (creates missing dirs)
                    path/to/dir/       write to this directory, keeping INPUT basename
                                       (or URL basename when INPUT is stdin)
                    path/to/existing/  same as above for an existing directory
                    - or stdout        write to standard output
                    (empty/omitted)    write to stdout when INPUT is stdin; otherwise
                                       backup and overwrite the INPUT file

flags:
  --ignore XPATH        XPath expression selecting nodes/attributes to ignore; may be repeated
  --ignore-from FILE    file of XPath expressions, one per line, "#" lines skipped; may be repeated
  --ignore-no-defaults  do not ignore the default set of XPath expressions (shown below)
  --reorder             reorder elements in the output to match baseline document order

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
	var xpaths stringSliceFlag
	var xpathFiles stringSliceFlag
	var reorder, ignoreNoDefaults bool

	var ignore []string
	for _, s := range strings.Split(strings.ReplaceAll(defaultIgnore, "\r\n", "\n"), "\n") {
		s = strings.TrimSpace(s)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		ignore = append(ignore, s)
	}

	fs := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	fs.Var(&xpaths, "ignore", "XPath expression selecting nodes/attributes to ignore; may be repeated")
	fs.Var(&xpathFiles, "ignore-from", "file of XPath expressions, one per line; may be repeated")
	fs.BoolVar(&ignoreNoDefaults, "ignore-no-defaults", false, "do not ignore the default set of XPath expressions")
	fs.BoolVar(&reorder, "reorder", false, "reorder elements in the output to match baseline document order")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, usage, fs.Name())
		fmt.Fprintf(os.Stderr, "\nignored (default):\n  %s\n", strings.Join(ignore, "\n  "))
	}

	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}

	args := fs.Args()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "error: missing INPUT argument")
		fs.Usage()
		os.Exit(2)
	}

	if !ignoreNoDefaults {
		ignore = append(ignore, xpaths...)
	}

	ignoreXPaths, err := loadXPaths(ignore, []string(xpathFiles))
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
