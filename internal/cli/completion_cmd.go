package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
)

func runCompletion(_ *runner, _ context.Context, in invocation) exitCode {
	args, out, errout := in.args, in.stdout, in.stderr
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, "Usage: twi completion bash|zsh|fish")
		return exitOK
	}
	if len(args) != 1 {
		fmt.Fprintln(errout, "usage: twi completion bash|zsh|fish")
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
