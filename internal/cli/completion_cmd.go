package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/cli/parse"
)

// runCompletion prints the completion script of one shell. --help or -h
// before or after the shell name prints the help instead.
func runCompletion(_ *runner, _ context.Context, in invocation) exitCode {
	args, out, errout := in.args, in.stdout, in.stderr
	if slices.ContainsFunc(args, parse.IsHelp) {
		fmt.Fprintln(out, "Usage: twi "+completionSynopsis)
		return exitOK
	}
	if len(args) != 1 {
		fmt.Fprintln(errout, "Usage: twi "+completionSynopsis)
		return exitUsage
	}
	words := completionWords()
	var script string
	switch args[0] {
	case "bash":
		script = "complete -W '" + words + "' twi\n"
	case "zsh":
		script = "#compdef twi\n_arguments '1:command:(" + words + ")'\n"
	case "fish":
		script = "complete -c twi -f -a '" + words + "'\n"
	default:
		fmt.Fprintln(errout, "unsupported completion shell")
		return exitUsage
	}
	if _, err := io.WriteString(out, script); err != nil {
		return exitLocalIO
	}
	return exitOK
}

// completionWords is the first name of every command table row (no -P/-C).
func completionWords() string {
	table := commands()
	words := make([]string, len(table))
	for i, cmd := range table {
		words[i] = cmd.names[0]
	}
	return strings.Join(words, " ")
}
