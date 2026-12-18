package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/textsafe"
)

func (r *runner) runDoctorContext(ctx context.Context, in invocation) exitCode {
	stdout, stderr := in.stdout, in.stderr
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	parse.SetUsage(fs, doctorSynopsis)
	var cfgPath, account string
	fs.StringVar(&account, "account", "", "check the credential account `name` instead of the default one")
	var debugFlags parse.DebugFlags
	parse.AddConfig(fs, &cfgPath)
	parse.AddDebug(fs, &debugFlags)
	if err := parse.Flags(fs, in.args, stdout, stderr); err != nil {
		return parse.Exit(err)
	}

	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected doctor positional arguments")
		return exitUsage
	}
	if err := parse.ValidateAccount(account); err != nil {
		fmt.Fprintln(stderr, parse.RedactErrorText(err.Error()))
		return exitUsage
	}
	overrides := config.Overrides{ConfigPath: cfgPath}
	parse.ApplyDebug(&overrides, debugFlags)
	cfg, diagnostics, loadErr := config.LoadWithDiagnostics(r.environ, overrides)
	if loadErr != nil {
		fallback, err := config.LoadEnvOnly(r.environ, overrides)
		if err != nil {
			parse.ReportConfigError(stderr, err)
			return exitInternal
		}
		cfg = fallback
	}
	// Unknown modes are left to the feature modes check, which lists them.
	cfg = parse.WithThemeColorWarnings(parse.WithDiagnosticWarnings(cfg, diagnostics))
	// applyAccountCredentials already records any load error on the status it
	// returns, so the error result itself is only a signal to skip ahead.
	credentialStatus, _ := r.applyAccountCredentials(ctx, &cfg, account)
	logger, closeLog, ok := parse.OpenDebug(cfg, r.environ, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	logger.Log(ctx, "cli.doctor.start")

	report := r.buildDoctorReport(ctx, cfg, loadErr)
	if credentialReportable(credentialStatus) {
		printDoctorCheck(stdout, credentialFileDoctorCheck(credentialStatus, account, parse.TwitchRedactor(cfg).WithPlaceholder(doctorRedactedMarker)))
	}
	for _, check := range report.Checks {
		printDoctorCheck(stdout, check)
	}
	logger.Log(ctx, "cli.doctor.complete", slog.Int("check_count", len(report.Checks)))
	return exitOK
}

// printDoctorCheck is the last stop before the terminal for every doctor
// line, including checks built outside doctor.RunWithOptions, so it strips terminal
// controls from the text a check may quote from a store or a remote error.
// Redaction already happened where each check was built.
func printDoctorCheck(stdout io.Writer, check doctor.Check) {
	fmt.Fprintf(stdout, "[%s] %s: %s\n", check.Status, textsafe.Display(check.Name), textsafe.Display(check.Detail))
}

// credentialReportable reports whether the credential load produced anything
// worth its own doctor check line: a store identity, a found record, or a
// load error.
func credentialReportable(s credentials.Resolution) bool {
	return s.Label != "" || s.Location != "" || s.Present || s.StoreErr != nil
}

// doctorRedactedMarker is the placeholder doctor lines print for a
// credential, as internal/doctor's checks do.
const doctorRedactedMarker = "[redacted]"

// credentialFileDoctorCheck reports the credential load in status for
// account, empty for the default one. redactor removes the configured secrets
// and credential patterns from a store error while keeping the rest of its
// text, which names what failed.
func credentialFileDoctorCheck(status credentials.Resolution, account string, redactor secret.Redactor) doctor.Check {
	label := strings.TrimSpace(status.Label)
	if label == "" {
		label = "credential store"
	}
	location := strings.TrimSpace(status.Location)
	if location == "" {
		location = label
	}
	displayLocation := config.RedactDisplayValue(location)
	if status.StoreErr != nil {
		return doctor.Check{
			Name:   label,
			Status: doctor.StatusWarn,
			Detail: fmt.Sprintf("%s load failed: %s; using env/config/defaults", displayLocation, redactor.RedactDisplay(status.StoreErr.Error())),
		}
	}
	if status.Present {
		return doctor.Check{
			Name:   label,
			Status: doctor.StatusOK,
			Detail: displayLocation + " loaded",
		}
	}
	login := "twi login"
	if account != "" {
		login += " --account " + account
	}
	return doctor.Check{
		Name:   label,
		Status: doctor.StatusWarn,
		Detail: displayLocation + " not found; run `" + login + "` after configuring a Twitch app client",
	}
}
