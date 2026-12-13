package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/paths"
)

func (r *runner) runConfig(ctx context.Context, in invocation) exitCode {
	args, stdout, stderr := in.args, in.stdout, in.stderr
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(stdout, "usage: twi config show|path")
		return exitOK
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: twi config show|path")
		return exitUsage
	}

	switch args[0] {
	case "path":
		cfgPath, err := parse.ConfigPath("config path", args[1:], stdout, stderr)
		if err != nil {
			return parse.Exit(err)
		}
		path := strings.TrimSpace(cfgPath)
		if path == "" {
			path, err = paths.FromEnviron(r.environ).ConfigFile()
			if err != nil {
				fmt.Fprintf(stderr, "config path: %s\n", config.RedactDisplayValue(err.Error()))
				return exitInternal
			}
		}
		fmt.Fprintln(stdout, config.RedactDisplayValue(path))
		return exitOK
	case "show":
		cfgPath, err := parse.ConfigPath("config show", args[1:], stdout, stderr)
		if err != nil {
			return parse.Exit(err)
		}
		cfg, ok := parse.LoadConfig(r.environ, cfgPath, stderr)
		if !ok {
			return exitInternal
		}
		// A broken credential store must not hide the config itself: warn and
		// print what loaded, mirroring doctor's tolerance for the same error.
		if _, err := r.applyAccountCredentials(ctx, &cfg, ""); err != nil {
			fmt.Fprintf(stderr, "warning: load credentials: %s\n", config.RedactDisplayValue(err.Error()))
		}
		fmt.Fprint(stdout, cfg.RedactedString())
		return exitOK
	default:
		fmt.Fprintf(stderr, "unknown config command %q\n", args[0])
		return exitUsage
	}
}
