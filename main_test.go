package main

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
)

func TestDefaultXPathsAreValid(t *testing.T) {
	baselineXML := []byte(`<?xml version="1.0"?><document toolsVersion="1" targetRuntime="iOS.CocoaTouch" useAutolayout="YES"><plugIn identifier="com.apple.InterfaceBuilder.IBCocoaTouchPlugin" version="1"/><rect key="frame" x="0"/><point key="canvasLocation" x="1"/></document>`)
	modifiedXML := []byte(`<?xml version="1.0"?><document useAutolayout="NO" targetRuntime="new.runtime" toolsVersion="2"><plugIn version="2" identifier="new.plugin"/><rect key="frame" x="10"/><point key="canvasLocation" x="11"/></document>`)
	tempDir := t.TempDir()
	baseline := tempDir + "/baseline.storyboard"
	modified := tempDir + "/modified.storyboard"
	if err := os.WriteFile(baseline, baselineXML, 0o644); err != nil {
		t.Fatalf("write baseline: %v", err)
	}
	if err := os.WriteFile(modified, modifiedXML, 0o644); err != nil {
		t.Fatalf("write modified: %v", err)
	}

	xpaths := parseXPathRecords([]byte(defaultIgnore), '\n')
	got, err := revertStoryboard(baseline, modified, xpaths, false)
	if err != nil {
		t.Fatalf("embedded default XPath failed: %v", err)
	}
	for _, want := range []string{`toolsVersion="1"`, `targetRuntime="iOS.CocoaTouch"`, `useAutolayout="YES"`, `identifier="com.apple.InterfaceBuilder.IBCocoaTouchPlugin"`, `version="1"`, `key="frame" x="0"`, `key="canvasLocation" x="1"`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("filtered storyboard does not contain %q:\n%s", want, got)
		}
	}
}

func TestRevertStoryboardRejectsInvalidXPath(t *testing.T) {
	xml := []byte(`<?xml version="1.0"?><document/>`)
	tempDir := t.TempDir()
	baseline := tempDir + "/baseline.storyboard"
	modified := tempDir + "/modified.storyboard"
	for _, path := range []string{baseline, modified} {
		if err := os.WriteFile(path, xml, 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	if _, err := revertStoryboard(baseline, modified, []string{`//(document|plugIn)/@version`}, false); err == nil {
		t.Fatal("expected invalid XPath to return an error")
	}
}

func TestLoadXPathsUsesDeterministicSourceOrder(t *testing.T) {
	tempDir := t.TempDir()
	lineFile := tempDir + "/lines.xpath"
	nulFile := tempDir + "/records.xpath0"
	if err := os.WriteFile(lineFile, []byte("//line-one\n# comment\n\n//line-two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nulFile, []byte(" //nul-one \x00# comment\x00\x00//nul-two\x00"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := loadXPaths(
		[]string{"substring(@value, 1, 2)", "//cli-two"},
		[]string{lineFile},
		[]string{nulFile},
		true,
	)
	if err != nil {
		t.Fatalf("loadXPaths: %v", err)
	}
	want := append([]string{}, parseXPathRecords([]byte(defaultIgnore), '\n')...)
	want = append(want,
		"substring(@value, 1, 2)",
		"//cli-two",
		"//line-one",
		"//line-two",
		"//nul-one",
		"//nul-two",
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rules:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestLoadXPathsCanOmitDefaults(t *testing.T) {
	got, err := loadXPaths([]string{"//explicit"}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"//explicit"}) {
		t.Fatalf("got %#v", got)
	}
}

func TestReadXPathFileSupportsNewlineAndNULRecords(t *testing.T) {
	tempDir := t.TempDir()
	tests := []struct {
		name      string
		content   []byte
		delimiter byte
	}{
		{"newline", []byte("# skip me\r\n //foo \r\n\r\n//bar\n"), '\n'},
		{"nul", []byte("# skip me\x00 //foo \x00\x00//bar\x00"), 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := tempDir + "/" + tc.name
			if err := os.WriteFile(path, tc.content, 0o644); err != nil {
				t.Fatal(err)
			}
			records, err := readXPathFile(path, tc.delimiter)
			if err != nil {
				t.Fatalf("readXPathFile: %v", err)
			}
			if !reflect.DeepEqual(records, []string{"//foo", "//bar"}) {
				t.Fatalf("records = %#v", records)
			}
		})
	}
}

func runForTest(args ...string) (int, string, string) {
	var stdout, stderr strings.Builder
	code := run(args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRunHelpCommands(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		noColor bool
	}{
		{name: "root flag", args: []string{"--help"}},
		{name: "root short flag", args: []string{"-h"}},
		{name: "help", args: []string{"help"}},
		{name: "help contextual", args: []string{"help", "--help"}},
		{name: "xpath", args: []string{"help", "xpath"}},
		{name: "examples", args: []string{"help", "examples"}},
		{name: "all", args: []string{"help", "all"}},
		{name: "revert contextual", args: []string{"revert", "--help"}},
		{name: "no color before help", args: []string{"--no-color", "--help"}, noColor: true},
		{name: "no color after help", args: []string{"--help", "--no-color"}, noColor: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runForTest(tc.args...)
			if code != 0 {
				t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
			}
			if strings.TrimSpace(stdout) == "" {
				t.Error("help output is empty")
			}
			if tc.noColor && strings.Contains(stdout, "\x1b[") {
				t.Error("--no-color output contains terminal escape sequences")
			}
			if stderr != "" {
				t.Errorf("unexpected stderr:\n%s", stderr)
			}
		})
	}
}

func TestDefaultsCommandIsVerbatim(t *testing.T) {
	code, stdout, stderr := runForTest("defaults")
	if code != 0 {
		t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
	}
	if stdout != defaultIgnore {
		t.Fatalf("defaults output differs from embedded file:\n got: %q\nwant: %q", stdout, defaultIgnore)
	}
}

func TestRunRejectsInvalidGrammar(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"missing command", nil},
		{"help usage", []string{"help", "usage"}},
		{"help defaults", []string{"help", "defaults"}},
		{"missing filepath", []string{"revert"}},
		{"multiple files", []string{"revert", "one.storyboard", "two.storyboard"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runForTest(tc.args...)
			if code != 2 {
				t.Fatalf("exit = %d, stdout=%q, stderr=%q", code, stdout, stderr)
			}
			if stdout != "" {
				t.Errorf("unexpected stdout: %q", stdout)
			}
			if strings.TrimSpace(stderr) == "" {
				t.Error("missing error output")
			}
		})
	}
}

func TestRevertValidation(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"modified stdin needs base", []string{"revert", "stdin"}, "--base is required"},
		{"both streams stdin", []string{"revert", "--base", "-", "stdin"}, "cannot both use stdin"},
		{"stream baseline revision", []string{"revert", "--base", "stdin", "--revision", "12", "Main.storyboard"}, "--revision cannot be used"},
		{"empty revision", []string{"revert", "--revision=", "Main.storyboard"}, "--revision cannot be empty"},
		{"empty rule", []string{"revert", "--rule=", "Main.storyboard"}, "--rule cannot be empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runForTest(tc.args...)
			if code != 2 {
				t.Fatalf("exit = %d, stdout=%q, stderr=%q", code, stdout, stderr)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("stderr does not contain %q:\n%s", tc.want, stderr)
			}
		})
	}
}

func TestKongPreservesLiteralFlagValues(t *testing.T) {
	commandLine := &cli{}
	parser, err := kong.New(commandLine, kong.Exit(func(int) {}))
	if err != nil {
		t.Fatal(err)
	}
	base := "svn+ssh://user@example.com/repo/Main@special.storyboard"
	rule := "substring(@value, 1, 2)"
	rule2 := "//*[@title='one,two']"
	output := "out:name,file.storyboard"
	input := "input@name,one.storyboard"
	if _, err := parser.Parse([]string{
		"revert",
		"-b", base,
		"-r", "123",
		"--rule", rule,
		"--rule", rule2,
		"--rules-from", "rules,one.xpath",
		"--rules-from0", "rules,two.xpath0",
		"--no-defaults",
		"--normalize",
		"-o", output,
		input,
	}); err != nil {
		t.Fatal(err)
	}
	if commandLine.Revert.Base != base || commandLine.Revert.Output != output || commandLine.Revert.Input != input {
		t.Fatalf("literal values changed: %#v", commandLine.Revert)
	}
	if commandLine.Revert.Revision == nil || *commandLine.Revert.Revision != "123" {
		t.Fatalf("revision = %#v", commandLine.Revert.Revision)
	}
	if !reflect.DeepEqual(commandLine.Revert.Rule, []string{rule, rule2}) {
		t.Fatalf("rules = %#v", commandLine.Revert.Rule)
	}
	if !reflect.DeepEqual(commandLine.Revert.RulesFrom, []string{"rules,one.xpath"}) ||
		!reflect.DeepEqual(commandLine.Revert.RulesFrom0, []string{"rules,two.xpath0"}) {
		t.Fatalf("rule files were split: %#v %#v", commandLine.Revert.RulesFrom, commandLine.Revert.RulesFrom0)
	}
	if !commandLine.Revert.NoDefaults || !commandLine.Revert.Normalize {
		t.Fatalf("boolean flags were not parsed: %#v", commandLine.Revert)
	}
}

func TestProcessSpecUsesLiteralBaseAndRevision(t *testing.T) {
	baseline := []byte(`<?xml version="1.0"?><document value="old"/>`)
	modified := []byte(`<?xml version="1.0"?><document value="new"/>`)
	modifiedPath := t.TempDir() + "/Main@local,copy.storyboard"
	if err := os.WriteFile(modifiedPath, modified, 0o644); err != nil {
		t.Fatal(err)
	}

	const base = "svn+ssh://user@example.com/repo/Main@special.storyboard"
	var resolved, revision string
	var stdout bytes.Buffer
	app := &application{
		stdin:  strings.NewReader(""),
		stdout: &stdout,
		resolveURL: func(value string) (string, error) {
			resolved = value
			return value, nil
		},
		svnCat: func(value, rev string) ([]byte, error) {
			if value != base {
				t.Fatalf("svnCat base = %q", value)
			}
			revision = rev
			return baseline, nil
		},
	}
	spec := inputSpec{input: modifiedPath, base: base, revision: "123", output: "stdout"}
	if err := processSpec(app, spec, []string{"/document/@value"}, false); err != nil {
		t.Fatal(err)
	}
	if resolved != base || revision != "123" {
		t.Fatalf("resolved=%q revision=%q", resolved, revision)
	}
	if !strings.Contains(stdout.String(), `value="old"`) {
		t.Fatalf("output was not reverted:\n%s", stdout.String())
	}
}

func TestProcessSpecSupportsEitherStdinSource(t *testing.T) {
	baseline := []byte(`<?xml version="1.0"?><document value="old"/>`)
	modified := []byte(`<?xml version="1.0"?><document value="new"/>`)

	t.Run("baseline", func(t *testing.T) {
		modifiedPath := t.TempDir() + "/Main.storyboard"
		if err := os.WriteFile(modifiedPath, modified, 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		app := &application{
			stdin:      bytes.NewReader(baseline),
			stdout:     &stdout,
			resolveURL: func(string) (string, error) { return "", errors.New("unexpected resolve") },
			svnCat:     func(string, string) ([]byte, error) { return nil, errors.New("unexpected svn cat") },
		}
		spec := inputSpec{input: modifiedPath, base: "stdin", revision: "HEAD", output: "stdout"}
		if err := processSpec(app, spec, []string{"/document/@value"}, false); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stdout.String(), `value="old"`) {
			t.Fatalf("output was not reverted:\n%s", stdout.String())
		}
	})

	t.Run("modified", func(t *testing.T) {
		var stdout bytes.Buffer
		app := &application{
			stdin:      bytes.NewReader(modified),
			stdout:     &stdout,
			resolveURL: func(value string) (string, error) { return value, nil },
			svnCat:     func(string, string) ([]byte, error) { return baseline, nil },
		}
		spec := inputSpec{input: "-", base: "https://example.com/Main.storyboard", revision: "HEAD"}
		if err := processSpec(app, spec, []string{"/document/@value"}, false); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stdout.String(), `value="old"`) {
			t.Fatalf("output was not reverted:\n%s", stdout.String())
		}
	})
}

func TestMissingImplicitBaseSuggestsBaseFlag(t *testing.T) {
	path := t.TempDir() + "/Main.storyboard"
	if err := os.WriteFile(path, []byte(`<?xml version="1.0"?><document/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &application{
		stdin:  strings.NewReader(""),
		stdout: &strings.Builder{},
		resolveURL: func(string) (string, error) {
			return "", errors.New("not a working copy")
		},
		svnCat: func(string, string) ([]byte, error) {
			return nil, errors.New("unexpected svn cat")
		},
	}
	err := processSpec(app, inputSpec{input: path, revision: "HEAD"}, nil, false)
	if err == nil || !strings.Contains(err.Error(), "use --base") {
		t.Fatalf("error = %v", err)
	}
}

func TestPrintHelpTopics(t *testing.T) {
	topics := []struct {
		name  string
		topic string
	}{
		{name: "default"},
		{name: "usage", topic: "usage"},
		{name: "xpath", topic: "xpath"},
		{name: "examples", topic: "examples"},
		{name: "all", topic: "all"},
	}
	for _, tc := range topics {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if err := printHelp(&out, "storyboardfilter", tc.topic); err != nil {
				t.Fatalf("printHelp: %v", err)
			}
			if strings.TrimSpace(out.String()) == "" {
				t.Error("help output is empty")
			}
		})
	}
}

func TestPrintHelpRejectsUnsupportedTopics(t *testing.T) {
	for _, topic := range []string{"defaults", "unknown"} {
		if err := printHelp(&strings.Builder{}, "storyboardfilter", topic); err == nil {
			t.Errorf("expected an error for help topic %q", topic)
		}
	}
}
