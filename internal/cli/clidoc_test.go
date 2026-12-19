package cli

import (
	"bytes"
	"flag"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/template"

	"github.com/worxbend/twi/internal/goldentest"
)

// The CLI reference in docs/cli.md and the twi(1) man page in docs/man/twi.1
// are generated from every command's --help, which package flag prints from
// the command's FlagSet (PrintDefaults). TestCLIReference fails while either
// file differs from the code; `go test ./internal/cli -run TestCLIReference
// -update` (or TWI_UPDATE_GOLDENS=1) rewrites both through goldentest.
// Test-only, so it spends none of the package budget.

var (
	cliDocPath = filepath.Join("..", "..", "docs", "cli.md")
	cliManPath = filepath.Join("..", "..", "docs", "man", "twi.1")
)

// cliDocFlag is one flag and its aliases as PrintDefaults prints them.
type cliDocFlag struct {
	Names              []string // "--count", "-c": long names first
	Arg, Default, Text string
}

// cliDocCommand is one help text, split into its parts.
type cliDocCommand struct {
	Line    string   // "history status", the args before --help
	Aliases []string // "-P" for produce
	Usage   []string // synopsis lines without "Usage:"; a continuation keeps its indent
	Prose   []string
	Flags   []cliDocFlag
}

// cliDocPages are the help texts the reference documents: every pinned
// help text except the alias and top-level usage pins, which repeat others.
func cliDocPages() [][]string {
	var pages [][]string
	for _, pin := range helpGoldenPins {
		n := len(pin.args)
		if n < 2 || pin.args[n-1] != "--help" || strings.HasPrefix(pin.args[0], "-") {
			continue
		}
		pages = append(pages, pin.args[:n-1])
	}
	return pages
}

var (
	// flagLine is PrintDefaults' first line of a flag: "  -name type" with
	// the usage after a tab when name and type fit in four columns.
	flagLine    = regexp.MustCompile(`^  -(\S+)(?: (\S+))?(?:\t(.*))?$`)
	flagDefault = regexp.MustCompile(` \(default (.+)\)$`)
)

// parseCLIHelp splits a help text into usage, prose and PrintDefaults flags.
func parseCLIHelp(line []string, help string) cliDocCommand {
	cmd := cliDocCommand{Line: strings.Join(line, " ")}
	var flags []cliDocFlag
	inUsage := false
	for text := range strings.SplitSeq(strings.TrimRight(help, "\n"), "\n") {
		switch {
		case strings.HasPrefix(text, "Usage: twi "):
			cmd.Usage = append(cmd.Usage, strings.TrimPrefix(text, "Usage: "))
		case text == "Usage:":
			inUsage = true
		case inUsage && strings.HasPrefix(text, "  "):
			cmd.Usage = append(cmd.Usage, strings.TrimPrefix(text, "  "))
		case flagLine.MatchString(text):
			m := flagLine.FindStringSubmatch(text)
			flags = append(flags, cliDocFlag{Names: []string{m[1]}, Arg: m[2], Text: m[3]})
		case strings.HasPrefix(text, "    \t") && len(flags) > 0:
			last := &flags[len(flags)-1]
			last.Text = strings.TrimSpace(last.Text + " " + strings.TrimPrefix(text, "    \t"))
		case text == "Flags:":
		default:
			inUsage = false
			cmd.Prose = append(cmd.Prose, text)
		}
	}
	cmd.Prose = trimBlankLines(cmd.Prose)
	cmd.Flags = groupCLIAliases(flags)
	return cmd
}

// groupCLIAliases splits each default off its text and merges flags with the
// same argument, text and default, such as --count and -c, into one row.
func groupCLIAliases(flags []cliDocFlag) []cliDocFlag {
	var out []cliDocFlag
	for _, f := range flags {
		if m := flagDefault.FindStringSubmatch(f.Text); m != nil {
			f.Text = strings.TrimSuffix(f.Text, m[0])
			if unquoted, err := strconv.Unquote(m[1]); err == nil {
				m[1] = unquoted
			}
			f.Default = m[1]
		}
		i := slices.IndexFunc(out, func(o cliDocFlag) bool {
			return o.Arg == f.Arg && o.Text == f.Text && o.Default == f.Default
		})
		if i < 0 {
			out = append(out, f)
			continue
		}
		out[i].Names = append(out[i].Names, f.Names...)
	}
	slices.SortStableFunc(out, func(a, b cliDocFlag) int {
		return strings.Compare(strings.ToLower(longestName(a.Names)), strings.ToLower(longestName(b.Names)))
	})
	for i := range out {
		slices.SortStableFunc(out[i].Names, func(a, b string) int { return len(b) - len(a) })
		for j, name := range out[i].Names {
			out[i].Names[j] = map[bool]string{true: "--", false: "-"}[len(name) > 1] + name
		}
	}
	return out
}

func longestName(names []string) string {
	return slices.MaxFunc(names, func(a, b string) int { return len(a) - len(b) })
}

func trimBlankLines(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// cliDocCommands runs every documented help text through RunContext.
func cliDocCommands(t *testing.T) []cliDocCommand {
	t.Helper()
	var cmds []cliDocCommand
	for _, line := range cliDocPages() {
		run := runCLI(t, newTestRunner(t), append(slices.Clone(line), "--help")...)
		if run.code != 0 || run.stderr != "" {
			t.Fatalf("twi %s --help: exit %d, stderr %q", strings.Join(line, " "), run.code, run.stderr)
		}
		cmd := parseCLIHelp(line, run.stdout)
		if row, ok := findCommand(line[0]); ok && len(line) == 1 {
			cmd.Aliases = row.names[1:]
		}
		cmds = append(cmds, cmd)
	}
	return cmds
}

func cliDocAnchor(line string) string { return "twi-" + strings.ReplaceAll(line, " ", "-") }

func cliDocCell(text string) string { return strings.ReplaceAll(text, "|", `\|`) }

var cliDocFuncs = template.FuncMap{
	"anchor": cliDocAnchor,
	"cell":   cliDocCell,
	"join":   strings.Join,
	"code": func(names []string) string {
		return "`" + strings.Join(names, "`, `") + "`"
	},
}

var cliMarkdown = template.Must(template.New("md").Funcs(cliDocFuncs).Parse(`# CLI reference

<!-- Generated from each command's --help by TestCLIReference in
internal/cli/clidoc_test.go. Do not edit; run
go test ./internal/cli -run TestCLIReference -update -->

This page lists every ` + "`twi`" + ` command and flag, generated from the
flag definitions, so it always matches the binary. Exit codes, output records
and examples are in [automation.md](automation.md); configuration keys and
environment variables are in [config.md](config.md). ` + "`twi --help`" + `
and ` + "`twi COMMAND --help`" + ` print the same text.

Flags take one or two leading dashes: ` + "`-channel`" + ` and ` + "`--channel`" + ` are the same flag.

{{range .}}- [twi {{.Line}}](#{{anchor .Line}})
{{end}}{{range .}}
## twi {{.Line}}
{{if .Aliases}}
Alias: {{range .Aliases}}` + "`twi {{.}}`" + `{{end}}
{{end}}
` + "```text" + `
{{range .Usage}}{{.}}
{{end}}` + "```" + `
{{if .Prose}}
` + "```text" + `
{{range .Prose}}{{.}}
{{end}}` + "```" + `
{{end}}{{if .Flags}}
| Flag | Value | Default | Description |
| --- | --- | --- | --- |
{{range .Flags}}| {{code .Names}} | {{.Arg}} | {{if .Default}}` + "`{{.Default}}`" + `{{end}} | {{cell .Text}} |
{{end}}{{end}}{{end}}`))

func renderCLIMarkdown(t *testing.T, cmds []cliDocCommand) string {
	t.Helper()
	var b bytes.Buffer
	if err := cliMarkdown.Execute(&b, cmds); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestCLIReference fails while docs/cli.md or docs/man/twi.1 differs from
// what the help texts generate; -update rewrites them.
func TestCLIReference(t *testing.T) {
	t.Parallel()
	cmds := cliDocCommands(t)
	goldentest.Assert(t, cliDocPath, renderCLIMarkdown(t, cmds))
	goldentest.Assert(t, cliManPath, renderCLIMan(t, cmds))
}

// TestCLIReferenceCoversEveryCommand fails when a command table row, or a
// subcommand its synopsis lists (history's status|prune|..., config's
// show|path, profile's list|show|set) with help of its own, has no help pin,
// so neither can ship without a reference section. Listed words whose --help
// prints the command's help, such as completion's shells and account's verbs,
// need none.
func TestCLIReferenceCoversEveryCommand(t *testing.T) {
	t.Parallel()
	pages := cliDocPages()
	pinned := func(line ...string) bool {
		return slices.ContainsFunc(pages, func(page []string) bool { return slices.Equal(page, line) })
	}
	for _, row := range commands() {
		name := row.names[0]
		if !pinned(name) {
			t.Errorf("command %q has no help pin, so docs/cli.md does not document it", name)
		}
		fields := strings.Fields(row.synopsis)
		if len(fields) < 2 || !strings.Contains(fields[1], "|") {
			continue
		}
		own := runCLI(t, newTestRunner(t), name, "--help").stdout
		for sub := range strings.SplitSeq(fields[1], "|") {
			run := runCLI(t, newTestRunner(t), name, sub, "--help")
			if run.code == int(exitOK) && run.stdout != own && !pinned(name, sub) {
				t.Errorf("subcommand %q has no help pin, so docs/cli.md does not document it", name+" "+sub)
			}
		}
	}
}

// TestParseCLIHelpMatchesFlagSet checks the help parser against the FlagSet
// itself for the two commands whose flags a helper builds: every name, usage
// and default PrintDefaults printed must parse back to the same values.
func TestParseCLIHelpMatchesFlagSet(t *testing.T) {
	t.Parallel()
	for name, add := range map[string]func(*flag.FlagSet){
		"produce": func(fs *flag.FlagSet) { addProducerFlags(fs, &producerOptions{}) },
		"consume": func(fs *flag.FlagSet) { addConsumeFlags(fs, &consumeOptions{}) },
	} {
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		add(fs)
		parsed := map[string]cliDocFlag{}
		for _, f := range parseCLIHelp([]string{name}, runCLI(t, newTestRunner(t), name, "--help").stdout).Flags {
			for _, n := range f.Names {
				parsed[strings.TrimLeft(n, "-")] = f
			}
		}
		count := 0
		fs.VisitAll(func(f *flag.Flag) {
			count++
			arg, usage := flag.UnquoteUsage(f)
			got, ok := parsed[f.Name]
			if !ok || got.Text != usage || got.Arg != arg || (got.Default != "" && got.Default != f.DefValue) {
				t.Errorf("%s --%s: parsed %+v; FlagSet has arg %q, usage %q, default %q", name, f.Name, got, arg, usage, f.DefValue)
			}
		})
		if len(parsed) != count {
			t.Errorf("%s: parsed %d flag names, FlagSet has %d", name, len(parsed), count)
		}
	}
}
