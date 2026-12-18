package cli

import (
	"context"
	"fmt"
	"runtime/debug"
)

// buildVersion is set by release builds through -ldflags -X.
var buildVersion = "development"

func runVersion(_ *runner, _ context.Context, in invocation) exitCode {
	args, out, errout := in.args, in.stdout, in.stderr
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(out, "Usage: twi version")
		return exitOK
	}
	if len(args) > 0 {
		fmt.Fprintln(errout, "version takes no arguments")
		return exitUsage
	}
	version, revision := buildIdentity()
	if _, err := fmt.Fprintf(out, "twi %s (%s)\n", version, revision); err != nil {
		return exitLocalIO
	}
	return exitOK
}

// buildIdentity is the release version and VCS revision of this binary, as
// `twi version` and the doctor build line report them.
func buildIdentity() (version, revision string) {
	version, revision = buildVersion, "unknown"
	if info, ok := debug.ReadBuildInfo(); ok {
		if (version == "development" || version == "") && info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		}
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				revision = s.Value
			}
		}
	}
	return version, revision
}
