package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"strings"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	xansi "github.com/charmbracelet/x/ansi"
)

//go:embed internal/help/usage.md
var usageHelp string

//go:embed internal/help/xpath.md
var xpathHelp string

//go:embed internal/help/examples.md
var examplesHelp string

//go:embed internal/help/defaults.md
var defaultsHelp string

//const defaultStyle = "tokyo-night"

const (
	codeBlockFormatterName       = "storyboardfilter-terminal16m"
	codeBackgroundColor          = "#262626"
	defaultXPathRulesPlaceholder = "{{DEFAULT_XPATH_RULES}}"
	helpWidth                    = 80
)

type codeBlockFormatter struct {
	formatter chroma.Formatter
	width     int
}

func init() {
	formatters.Register(codeBlockFormatterName, codeBlockFormatter{
		formatter: formatters.TTY16m,
		width:     availableCodeBlockWidth(helpWidth, defaultStyle()),
	})
}

func (f codeBlockFormatter) Format(w io.Writer, style *chroma.Style, iterator chroma.Iterator) error {
	background := style.Get(chroma.Text).Background
	if background.IsSet() {
		var err error
		style, err = style.Builder().Transform(func(entry chroma.StyleEntry) chroma.StyleEntry {
			entry.Background = background
			return entry
		}).Build()
		if err != nil {
			return fmt.Errorf("applying uniform code background: %w", err)
		}
	}

	var highlighted bytes.Buffer
	if err := f.formatter.Format(&highlighted, style, iterator); err != nil {
		return fmt.Errorf("formatting highlighted code: %w", err)
	}

	padded := padCodeBlockRows(highlighted.String(), f.width, background)
	if _, err := io.WriteString(w, padded); err != nil {
		return fmt.Errorf("writing padded highlighted code: %w", err)
	}
	return nil
}

func availableCodeBlockWidth(width int, style ansi.StyleConfig) int {
	if style.Document.Indent != nil {
		width -= int(*style.Document.Indent)
	}
	if style.Document.Margin != nil {
		width -= 2 * int(*style.Document.Margin)
	}
	if style.CodeBlock.Indent != nil {
		width -= int(*style.CodeBlock.Indent)
	}
	if style.CodeBlock.Margin != nil {
		width -= int(*style.CodeBlock.Margin)
	}
	return max(width, 1)
}

func trueColorBackgroundEscape(background chroma.Colour) string {
	if !background.IsSet() {
		return ""
	}
	return fmt.Sprintf(
		"\x1b[48;2;%d;%d;%dm",
		background.Red(),
		background.Green(),
		background.Blue(),
	)
}

func padCodeBlockRows(value string, width int, background chroma.Colour) string {
	value = xansi.Hardwrap(value, width, true)
	if width < 1 {
		return value
	}

	backgroundEscape := trueColorBackgroundEscape(background)
	var padded strings.Builder
	for _, line := range strings.SplitAfter(value, "\n") {
		body, hasNewline := strings.CutSuffix(line, "\n")
		lineWidth := xansi.StringWidth(body)

		// A terminal reset after the final source newline is not another code row.
		if !hasNewline && lineWidth == 0 && xansi.Strip(body) == "" {
			padded.WriteString(body)
			continue
		}

		padded.WriteString(body)
		if padding := width - lineWidth; padding > 0 {
			padded.WriteString(backgroundEscape)
			padded.WriteString(strings.Repeat(" ", padding))
			if !hasNewline && backgroundEscape != "" {
				padded.WriteString(xansi.ResetStyle)
			}
		}
		if hasNewline {
			padded.WriteByte('\n')
		}
	}
	return padded.String()
}

func defaultStyle() ansi.StyleConfig {
	s := styles.TokyoNightStyleConfig

	bgCode := codeBackgroundColor
	s.Code.BackgroundColor = &bgCode
	if s.CodeBlock.Chroma == nil {
		s.CodeBlock.Chroma = &ansi.Chroma{}
	} else {
		chroma := *s.CodeBlock.Chroma
		s.CodeBlock.Chroma = &chroma
	}
	s.CodeBlock.Chroma.Text.BackgroundColor = &bgCode
	s.CodeBlock.Chroma.Background.BackgroundColor = &bgCode

	return s
}

func printHelp(w io.Writer, program, topic string) error {
	return printHelpWithColor(w, program, topic, false)
}

func printHelpWithColor(w io.Writer, program, topic string, isColor bool) error {
	usage := fmt.Sprintf(usageHelp, program, strings.TrimSpace(version))

	var markdown string
	switch topic {
	case "", "usage":
		markdown = usage
	case "xpath":
		markdown = xpathHelp
	case "examples":
		markdown = examplesHelp
	case "all":
		defaults := strings.Replace(
			defaultsHelp,
			defaultXPathRulesPlaceholder,
			strings.TrimSpace(defaultIgnore),
			1,
		)
		markdown = strings.Join([]string{usage, xpathHelp, examplesHelp, defaults}, "\n")
	default:
		return fmt.Errorf("unknown help topic %q (choose xpath, examples, or all)", topic)
	}

	return renderMarkdown(w, markdown, isColor)
}

func renderMarkdown(w io.Writer, markdown string, isColor bool) error {
	options := []glamour.TermRendererOption{
		glamour.WithTableWrap(false),
		glamour.WithEnvironmentConfig(),
		glamour.WithWordWrap(helpWidth),
	}
	if isColor {
		options = append(options,
			glamour.WithStyles(defaultStyle()),
			glamour.WithChromaFormatter(codeBlockFormatterName),
		)
	} else {
		options = append(options, glamour.WithStylePath("notty"))
	}

	renderer, err := glamour.NewTermRenderer(options...)
	if err != nil {
		return fmt.Errorf("configuring Markdown help renderer: %w", err)
	}
	defer renderer.Close()

	rendered, err := renderer.Render(markdown)
	if err != nil {
		return fmt.Errorf("rendering Markdown help: %w", err)
	}
	_, err = io.WriteString(w, rendered)
	return err
}
