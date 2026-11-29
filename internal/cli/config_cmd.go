package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/paths"
)

func (r *runner) runConfig(args []string, stdout, stderr io.Writer) exitCode {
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
		fs := flag.NewFlagSet("config path", flag.ContinueOnError)
		fs.SetOutput(stderr)
		var cfgPath string
		addConfigFlag(fs, &cfgPath)
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return exitOK
			}
			return exitUsage
		}
		if fs.NArg() != 0 {
			fmt.Fprintf(stderr, "unexpected config path argument %q\n", fs.Arg(0))
			return exitUsage
		}
		path := strings.TrimSpace(cfgPath)
		if path == "" {
			var err error
			path, err = paths.FromEnviron(r.environ).ConfigFile()
			if err != nil {
				fmt.Fprintf(stderr, "config path: %s\n", config.RedactDisplayValue(err.Error()))
				return exitInternal
			}
		}
		fmt.Fprintln(stdout, config.RedactDisplayValue(path))
		return exitOK
	case "show":
		cfgPath, code, ok := parseConfigPathFlag("config show", args[1:], stderr)
		if !ok {
			return code
		}
		cfg, ok := loadConfigOrReport(r.environ, cfgPath, stderr)
		if !ok {
			return exitInternal
		}
		// A broken credential store must not hide the config itself: warn and
		// print what loaded, mirroring doctor's tolerance for the same error.
		if _, err := r.applyAccountCredentials(context.Background(), &cfg, ""); err != nil {
			fmt.Fprintf(stderr, "warning: load credentials: %s\n", config.RedactDisplayValue(err.Error()))
		}
		fmt.Fprint(stdout, cfg.RedactedString())
		return exitOK
	default:
		fmt.Fprintf(stderr, "unknown config command %q\n", args[0])
		return exitUsage
	}
}
