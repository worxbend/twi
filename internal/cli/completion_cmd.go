package cli

import (
	"fmt"
	"io"
)

func runCompletion(args []string, out, errout io.Writer) exitCode {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, "Usage: twi completion bash|zsh|fish")
		return exitOK
	}
	if len(args) != 1 {
		fmt.Fprintln(errout, "usage: twi completion bash|zsh|fish")
		return exitUsage
	}
	commands := "chat produce consume record history version completion account config doctor login profile setup"
	var script string
	switch args[0] {
	case "bash":
		script = "complete -W '" + commands + "' twi\n"
	case "zsh":
		script = "#compdef twi\n_arguments '1:command:(" + commands + ")'\n"
	case "fish":
		script = "complete -c twi -f -a '" + commands + "'\n"
	default:
		fmt.Fprintln(errout, "unsupported completion shell")
		return exitUsage
	}
	if _, err := io.WriteString(out, script); err != nil {
		return exitLocalIO
	}
	return exitOK
}
