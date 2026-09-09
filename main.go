package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/alecthomas/kong"
)

//go:embed VERSION
var version string

//go:embed defaults.ignore
var defaultIgnore string

type cli struct {
	Color    bool            `default:"true" negatable:"" help:"Render Markdown help without terminal colors."`
	Help     helpCommand     `cmd:"" help:"Show usage or detailed help topics."`
	Defaults defaultsCommand `cmd:"" help:"Print the embedded default XPath rules verbatim."`
	Revert   revertCommand   `cmd:"" help:"Revert selected storyboard changes to a baseline."`
}

type helpCommand struct {
	XPath    helpXPathCommand    `cmd:"" name:"xpath" help:"Explain XPath rule behavior and syntax."`
	Examples helpExamplesCommand `cmd:"" help:"Show practical command-line examples."`
	All      helpAllCommand      `cmd:"" help:"Show all detailed help topics."`
}

type helpXPathCommand struct{}
type helpExamplesCommand struct{}
type helpAllCommand struct{}
type defaultsCommand struct{}

type revertCommand struct {
	Input      string   `arg:"" name:"filepath" help:"Modified storyboard path, or -/stdin."`
	Base       string   `short:"b" placeholder:"URI" help:"Baseline SVN URL, working-copy path, or -/stdin."`
	Revision   *string  `short:"r" placeholder:"REV" help:"SVN revision to use (default: HEAD)."`
	Output     string   `short:"o" placeholder:"FILE" help:"Output file, directory, or -/stdout."`
	Rule       []string `placeholder:"XPATH" sep:"none" help:"XPath rule to apply; may be repeated."`
	RulesFrom  []string `placeholder:"FILE" sep:"none" help:"Newline-delimited rule file; may be repeated."`
	RulesFrom0 []string `name:"rules-from0" placeholder:"FILE" sep:"none" help:"NUL-delimited rule file; may be repeated."`
	NoDefaults bool     `help:"Do not apply the embedded default rules."`
	Normalize  bool     `help:"Normalize sibling-element order to match the baseline."`
}

type application struct {
	stdin      io.Reader
	stdout     io.Writer
	isColor    bool
	resolveURL func(string) (string, error)
	svnCat     func(string, string) ([]byte, error)
}

type inputSpec struct {
	input    string
	base     string
	revision string
	output   string
}

func (c *helpCommand) Run(ctx *kong.Context, app *application) error {
	if ctx.Command() != "help" {
		return nil
	}
	return printHelpWithColor(app.stdout, "storyboardfilter", "usage", app.isColor)
}

func (*helpXPathCommand) Run(app *application) error {
	return printHelpWithColor(app.stdout, "storyboardfilter", "xpath", app.isColor)
}

func (*helpExamplesCommand) Run(app *application) error {
	return printHelpWithColor(app.stdout, "storyboardfilter", "examples", app.isColor)
}

func (*helpAllCommand) Run(app *application) error {
	return printHelpWithColor(app.stdout, "storyboardfilter", "all", app.isColor)
}

func (*defaultsCommand) Run(app *application) error {
	_, err := io.WriteString(app.stdout, defaultIgnore)
	return err
}

func (c *revertCommand) Validate() error {
	if isStdin(c.Input) {
		if c.Base == "" {
			return errors.New("--base is required when filepath is stdin")
		}
		if isStdin(c.Base) {
			return errors.New("modified storyboard and baseline cannot both use stdin")
		}
	}
	if isStdin(c.Base) && c.Revision != nil {
		return errors.New("--revision cannot be used with a baseline read from stdin")
	}
	if c.Revision != nil && *c.Revision == "" {
		return errors.New("--revision cannot be empty")
	}
	for _, rule := range c.Rule {
		if strings.TrimSpace(rule) == "" {
			return errors.New("--rule cannot be empty")
		}
	}
	return nil
}

func (c *revertCommand) Run(app *application) error {
	rules, err := loadXPaths(c.Rule, c.RulesFrom, c.RulesFrom0, !c.NoDefaults)
	if err != nil {
		return err
	}

	revision := "HEAD"
	if c.Revision != nil {
		revision = *c.Revision
	}

	spec := inputSpec{
		input:    c.Input,
		base:     c.Base,
		revision: revision,
		output:   c.Output,
	}
	return processSpec(app, spec, rules, c.Normalize)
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

type kongExit int

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if exit, ok := recovered.(kongExit); ok {
				code = int(exit)
				return
			}
			panic(recovered)
		}
	}()

	commandLine := &cli{}
	parser, err := kong.New(
		commandLine,
		kong.Name("storyboardfilter"),
		kong.Description("Revert unimportant Interface Builder changes against a baseline."),
		kong.Writers(stdout, stderr),
		kong.ConfigureHelp(kong.HelpOptions{NoExpandSubcommands: true, FlagsLast: true}),
		kong.Help(func(options kong.HelpOptions, ctx *kong.Context) error {
			return commandLine.printContextHelp(options, ctx)
		}),
		kong.Exit(func(exitCode int) { panic(kongExit(exitCode)) }),
	)
	if err != nil {
		fmt.Fprintf(stderr, "error: configuring command line: %v\n", err)
		return 2
	}

	ctx, err := parser.Parse(args)
	if err != nil {
		printParseError(parser, err, stderr, commandLine.Color)
		return 2
	}

	app := &application{
		stdin:      stdin,
		stdout:     stdout,
		isColor:    commandLine.Color,
		resolveURL: resolveURL,
		svnCat:     svnCat,
	}
	if err := ctx.Run(app); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func (c *cli) printContextHelp(options kong.HelpOptions, ctx *kong.Context) error {
	if command := ctx.Command(); command == "" || command == "help" {
		return printHelpWithColor(ctx.Stdout, "storyboardfilter", "usage", c.Color)
	}
	return kong.DefaultHelpPrinter(options, ctx)
}

func printParseError(parser *kong.Kong, err error, stderr io.Writer, isColor bool) {
	fmt.Fprintf(stderr, "error: %v\n\n", err)
	var parseErr *kong.ParseError
	if !errors.As(err, &parseErr) || parseErr.Context == nil {
		return
	}
	if command := parseErr.Context.Command(); command == "" || command == "help" {
		_ = printHelpWithColor(stderr, "storyboardfilter", "usage", isColor)
		return
	}
	stdout := parser.Stdout
	parser.Stdout = stderr
	_ = parseErr.Context.PrintUsage(true)
	parser.Stdout = stdout
}

func loadXPaths(cliXPaths, xpathFiles, xpathFiles0 []string, includeDefaults bool) ([]string, error) {
	var all []string
	if includeDefaults {
		all = append(all, parseXPathRecords([]byte(defaultIgnore), '\n')...)
	}
	all = append(all, cliXPaths...)

	for _, f := range xpathFiles {
		lines, err := readXPathFile(f, '\n')
		if err != nil {
			return nil, err
		}
		all = append(all, lines...)
	}
	for _, f := range xpathFiles0 {
		records, err := readXPathFile(f, 0)
		if err != nil {
			return nil, err
		}
		all = append(all, records...)
	}

	return all, nil
}

func readXPathFile(path string, delimiter byte) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading xpath file %q: %w", path, err)
	}
	return parseXPathRecords(data, delimiter), nil
}

func parseXPathRecords(data []byte, delimiter byte) []string {
	var records []string
	for _, value := range bytes.Split(data, []byte{delimiter}) {
		record := strings.TrimSpace(string(value))
		if record == "" || strings.HasPrefix(record, "#") {
			continue
		}
		records = append(records, record)
	}
	return records
}

// backupTimestamp is set once per invocation so all backups share the same suffix.
var backupTimestamp = time.Now().Format("20060102-150405")

// writeOutput resolves the output destination and writes the cleaned content.
func writeOutput(spec inputSpec, content []byte, stdout io.Writer) error {
	// Case 1: explicit stdout.
	if isStdout(spec.output) {
		_, err := stdout.Write(content)
		return err
	}

	// Case 2: no output specified.
	if spec.output == "" {
		if isStdin(spec.input) {
			// stdin → stdout
			_, err := stdout.Write(content)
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
	if spec.base != "" {
		u := strings.TrimRight(spec.base, "/")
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
func processSpec(app *application, spec inputSpec, ignoreXPaths []string, normalize bool) error {
	// Read the modified storyboard content.
	var modifiedBytes []byte
	var err error
	if isStdin(spec.input) {
		modifiedBytes, err = io.ReadAll(app.stdin)
		if err != nil {
			return fmt.Errorf("reading stdin: %w", err)
		}
	} else {
		modifiedBytes, err = os.ReadFile(spec.input)
		if err != nil {
			return fmt.Errorf("reading %q: %w", spec.input, err)
		}
	}

	var originalBytes []byte
	if isStdin(spec.base) {
		originalBytes, err = io.ReadAll(app.stdin)
		if err != nil {
			return fmt.Errorf("reading baseline from stdin: %w", err)
		}
	} else {
		svnTarget := spec.base
		if svnTarget == "" {
			svnTarget = spec.input
		}
		resolvedURL, resolveErr := app.resolveURL(svnTarget)
		if resolveErr != nil {
			if spec.base == "" {
				return fmt.Errorf("resolving baseline from %q (use --base when filepath is not in a working copy): %w", svnTarget, resolveErr)
			}
			return resolveErr
		}
		originalBytes, err = app.svnCat(resolvedURL, spec.revision)
		if err != nil {
			return err
		}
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

	cleaned, err := revertStoryboard(origFile.Name(), modFile.Name(), ignoreXPaths, normalize)
	if err != nil {
		return err
	}
	return writeOutput(spec, cleaned, app.stdout)
}

func svnCat(path string, revision string) ([]byte, error) {
	cmd := exec.Command("svn", "cat", "-r", revision, path)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("svn cat for %q at revision %q failed: %w: %s", path, revision, err, strings.TrimSpace(string(output)))
	}
	return output, nil
}
