package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"text/template"

	"github.com/worxbend/twi/internal/config"
)

// roffOption matches an option-like token: a leading dash after a space or
// opening bracket. man-pages(7) asks for \- there so copied text keeps the
// ASCII hyphen-minus; hyphens inside prose words stay as they are.
var roffOption = regexp.MustCompile(`(^|[\s(\[|=])(-{1,2}[A-Za-z0-9][\w-]*|-[A-Z]\b)`)

// roffLoneDash matches a dash standing alone, as in "- for stdin".
var roffLoneDash = regexp.MustCompile(`(^|\s)-([\s,]|$)`)

// roff escapes text for a man page body line: backslashes, option dashes,
// and a leading control character.
func roff(text string) string {
	text = strings.ReplaceAll(text, `\`, `\e`)
	text = roffOption.ReplaceAllStringFunc(text, func(m string) string {
		return strings.ReplaceAll(m, "-", `\-`)
	})
	text = roffLoneDash.ReplaceAllString(text, `$1\-$2`)
	if strings.HasPrefix(text, ".") || strings.HasPrefix(text, "'") {
		text = `\&` + text
	}
	return text
}

// roffCode escapes text shown verbatim, such as a synopsis: every dash.
func roffCode(text string) string {
	text = strings.ReplaceAll(text, `\`, `\e`)
	text = strings.ReplaceAll(text, "-", `\-`)
	if strings.HasPrefix(text, ".") || strings.HasPrefix(text, "'") {
		text = `\&` + text
	}
	return text
}

// exitStatusRow is one row of the docs/automation.md exit code table, which
// stays the single written source of the exit status contract.
type exitStatusRow struct{ Code, Meaning string }

// automationExitHeader starts the exit code table; its rows run to the first
// line that is not a table row.
const automationExitHeader = "| Code | Meaning |"

var automationExitRow = regexp.MustCompile(`^\| ([0-9]+(?: / [0-9]+)*) \| (.+) \|$`)

func automationExitStatus(t *testing.T) []exitStatusRow {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "automation.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, found := strings.Cut(string(data), "\n"+automationExitHeader+"\n| --- | --- |\n")
	if !found {
		t.Fatalf("docs/automation.md has no %q table", automationExitHeader)
	}
	var rows []exitStatusRow
	for line := range strings.SplitSeq(table, "\n") {
		m := automationExitRow.FindStringSubmatch(line)
		if m == nil {
			break
		}
		rows = append(rows, exitStatusRow{Code: m[1], Meaning: m[2]})
	}
	if len(rows) == 0 {
		t.Fatal("docs/automation.md exit code table has no rows")
	}
	return rows
}

var cliManFuncs = template.FuncMap{
	"roff":     roff,
	"code":     roffCode,
	"names":    func(names []string) string { return roffCode(strings.Join(names, ", ")) },
	"sub":      func(line string) bool { return strings.Contains(line, " ") },
	"unticked": func(text string) string { return strings.ReplaceAll(text, "`", "") },
}

var cliMan = template.Must(template.New("man").Funcs(cliManFuncs).Parse(`.\" Generated from each command's --help by TestCLIReference in
.\" internal/cli/clidoc_test.go. Do not edit; run
.\" go test ./internal/cli -run TestCLIReference -update
.TH TWI 1 "" "twi" "User Commands"
.SH NAME
twi \- terminal Twitch chat client and automation commands
.SH SYNOPSIS
.nf
{{range .Commands}}{{if not (sub .Line)}}{{range .Usage}}{{code .}}
{{end}}{{end}}{{end}}.fi
.SH DESCRIPTION
.B twi
runs an interactive Twitch chat terminal UI
.RB ( "twi chat" )
and headless commands that send
.RB ( "twi produce" ),
read
.RB ( "twi consume" )
and record
.RB ( "twi record" )
chat as JSON Lines.
Flags take one or two leading dashes.
.SH COMMANDS
{{range .Commands}}.SS "twi {{code .Line}}"
.nf
{{range .Usage}}{{code .}}
{{end}}.fi
{{if .Aliases}}.PP
Alias:{{range .Aliases}}
.B twi {{code .}}{{end}}
{{end}}{{if .Prose}}.PP
.nf
{{range .Prose}}{{roff .}}
{{end}}.fi
{{end}}{{range .Flags}}.TP
.B {{names .Names}}{{if .Arg}} \fI{{.Arg}}\fR{{end}}
{{roff .Text}}{{if .Default}} (default: {{code .Default}}){{end}}
{{end}}{{end}}.SH ENVIRONMENT
.nf
{{range .Environment}}{{code .}}
{{end}}.fi
.PP
See docs/config.md for each variable and the config.toml key it overrides.
.SH EXIT STATUS
{{range .ExitStatus}}.TP
.B {{.Code}}
{{roff (unticked .Meaning)}}
{{end}}.SH SEE ALSO
docs/cli.md, docs/automation.md, docs/config.md and docs/auth.md in the twi
source tree, also at https://github.com/worxbend/twi/tree/main/docs
`))

func renderCLIMan(t *testing.T, cmds []cliDocCommand) string {
	t.Helper()
	var b bytes.Buffer
	err := cliMan.Execute(&b, map[string]any{
		"Commands":    cmds,
		"Environment": config.EnvironmentNames(),
		"ExitStatus":  automationExitStatus(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}
