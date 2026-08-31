package main

import (
	"flag"
	"os"
	"strings"
	"testing"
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

	var xpaths []string
	for _, xpath := range strings.Split(defaultIgnore, "\n") {
		xpath = strings.TrimSpace(xpath)
		if xpath != "" && !strings.HasPrefix(xpath, "#") {
			xpaths = append(xpaths, xpath)
		}
	}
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

func TestLoadXPathsReadsFile(t *testing.T) {
	path := t.TempDir() + "/xpaths.txt"
	content := "//rect[@key='frame']\n# comment\n//document/@toolsVersion\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write xpath file: %v", err)
	}

	xpaths, err := loadXPaths([]string{"//plugIn"}, []string{path})
	if err != nil {
		t.Fatalf("loadXPaths returned error: %v", err)
	}
	if len(xpaths) != 3 {
		t.Fatalf("expected 3 xpaths, got %d: %v", len(xpaths), xpaths)
	}
	if xpaths[0] != "//plugIn" {
		t.Errorf("xpaths[0] = %q, want %q", xpaths[0], "//plugIn")
	}
}

func TestReadXPathFileSkipsComments(t *testing.T) {
	path := t.TempDir() + "/xpaths.txt"
	content := "# skip me\n//foo\n\n//bar\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write xpath file: %v", err)
	}

	lines, err := readXPathFile(path)
	if err != nil {
		t.Fatalf("readXPathFile: %v", err)
	}
	if len(lines) != 2 || lines[0] != "//foo" || lines[1] != "//bar" {
		t.Fatalf("unexpected lines: %v", lines)
	}
}

func TestParseInputSpec(t *testing.T) {
	cases := []struct {
		arg     string
		wantIn  string
		wantURL string
		wantRev string
	}{
		{"file.storyboard", "file.storyboard", "", "HEAD"},
		{"file.storyboard@BASE", "file.storyboard", "", "BASE"},
		{"file.storyboard,svn://host/repo@12", "file.storyboard", "svn://host/repo", "12"},
		{"-,svn://host/repo", "-", "svn://host/repo", "HEAD"},
	}
	for _, tc := range cases {
		spec, err := parseInputSpec(tc.arg)
		if err != nil {
			t.Errorf("parseInputSpec(%q): %v", tc.arg, err)
			continue
		}
		if spec.input != tc.wantIn || spec.url != tc.wantURL || spec.rev != tc.wantRev {
			t.Errorf("parseInputSpec(%q) = {%q,%q,%q}, want {%q,%q,%q}",
				tc.arg, spec.input, spec.url, spec.rev,
				tc.wantIn, tc.wantURL, tc.wantRev)
		}
	}
}

func TestStringSliceFlag(t *testing.T) {
	var f stringSliceFlag
	if err := f.Set("a"); err != nil {
		t.Fatal(err)
	}
	if err := f.Set("b"); err != nil {
		t.Fatal(err)
	}
	if got := f.String(); !strings.Contains(got, "a") || !strings.Contains(got, "b") {
		t.Fatalf("unexpected String(): %q", got)
	}
	if err := f.Set(""); err == nil {
		t.Fatal("expected error for empty value")
	}
}

func TestHelpTopicFlagAcceptsOptionalTopic(t *testing.T) {
	for _, tc := range []struct {
		arg  string
		want string
	}{
		{"--help", "usage"},
		{"--help=xpath", "xpath"},
		{"--help=EXAMPLES", "examples"},
	} {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		var help helpTopicFlag
		fs.Var(&help, "help", "help topic")
		if err := fs.Parse([]string{tc.arg}); err != nil {
			t.Fatalf("Parse(%q): %v", tc.arg, err)
		}
		if !help.set || help.topic != tc.want {
			t.Errorf("Parse(%q) = {%v, %q}, want {true, %q}", tc.arg, help.set, help.topic, tc.want)
		}
	}
}

func TestPrintHelpTopics(t *testing.T) {
	tests := []struct {
		topic   string
		want    []string
		notWant []string
	}{
		{"usage", []string{"USAGE:", "storyboardfilter [--revert XPATH]", "--help[=TOPIC]", "--revert-from FILE", "--no-defaults", "detailed help on available TOPIC:"}, []string{"--ignore", "--revert-ruleset", "--explicit-rulesets-only", "XPATH RULES:", "EXAMPLES:", "DEFAULTS:"}},
		{"xpath", []string{"XPATH RULES:", "libxml2 XPath 1.0", "Revert scope: element nodes versus attribute nodes"}, []string{"EXAMPLES:", "DEFAULTS:"}},
		{"examples", []string{"EXAMPLES:", "storyboardfilter Main.storyboard"}, []string{"XPATH RULES:", "DEFAULTS:"}},
		{"defaults", []string{`//rect[@key="frame"]`, `//point[@key="canvasLocation"]`}, []string{"XPATH RULES:", "EXAMPLES:", "DEFAULTS:"}},
		{"all", []string{"USAGE:", "XPATH RULES:", "EXAMPLES:", "DEFAULTS:"}, nil},
	}

	for _, tc := range tests {
		t.Run(tc.topic, func(t *testing.T) {
			var out strings.Builder
			if err := printHelp(&out, "storyboardfilter", tc.topic); err != nil {
				t.Fatalf("printHelp: %v", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output does not contain %q", want)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(out.String(), notWant) {
					t.Errorf("output unexpectedly contains %q", notWant)
				}
			}
		})
	}
}

func TestPrintHelpRejectsUnknownTopic(t *testing.T) {
	if err := printHelp(&strings.Builder{}, "storyboardfilter", "unknown"); err == nil {
		t.Fatal("expected an error for an unknown help topic")
	}
}

func TestPrintHelpAllUsesTopicOrder(t *testing.T) {
	var out strings.Builder
	if err := printHelp(&out, "storyboardfilter", "all"); err != nil {
		t.Fatalf("printHelp: %v", err)
	}

	last := -1
	for _, heading := range []string{"USAGE:", "XPATH RULES:", "EXAMPLES:", "DEFAULTS:"} {
		index := strings.Index(out.String(), heading)
		if index <= last {
			t.Fatalf("%q is missing or out of order", heading)
		}
		last = index
	}
}
