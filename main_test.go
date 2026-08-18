package main

import (
	"os"
	"strings"
	"testing"
)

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
		arg      string
		wantIn   string
		wantURL  string
		wantRev  string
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

