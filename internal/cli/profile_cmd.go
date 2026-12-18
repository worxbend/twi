package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

// runProfile implements `twi profile list|show|set <name>`, the theme
// management surface documented alongside the Ctrl+T settings view.
func (r *runner) runProfile(_ context.Context, in invocation) exitCode {
	environ, args, stdout, stderr := r.environ, in.args, in.stdout, in.stderr
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(stdout, "Usage: twi "+profileSynopsis)
		return exitOK
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "Usage: twi "+profileSynopsis)
		return exitUsage
	}

	switch args[0] {
	case "list":
		return runProfileList(environ, args[1:], stdout, stderr)
	case "show":
		return runProfileShow(environ, args[1:], stdout, stderr)
	case "set":
		return runProfileSet(environ, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown profile command %q\n", args[0])
		return exitUsage
	}
}

func runProfileList(environ, args []string, stdout, stderr io.Writer) exitCode {
	cfgPath, err := parse.ConfigPath("profile list", args, stdout, stderr)
	if err != nil {
		return parse.Exit(err)
	}
	cfg, ok := parse.LoadConfig(environ, cfgPath, stderr)
	if !ok {
		return exitInternal
	}
	active := strings.ToLower(strings.TrimSpace(cfg.UI.ThemeName))
	for _, name := range theme.Names() {
		marker := "  "
		if name == active {
			marker = "> "
		}
		fmt.Fprintf(stdout, "%s%s\n", marker, name)
	}
	return exitOK
}

func runProfileShow(environ, args []string, stdout, stderr io.Writer) exitCode {
	cfgPath, err := parse.ConfigPath("profile show", args, stdout, stderr)
	if err != nil {
		return parse.Exit(err)
	}
	cfg, ok := parse.LoadConfig(environ, cfgPath, stderr)
	if !ok {
		return exitInternal
	}
	palette := theme.Resolve(cfg.UI.ThemeName, theme.Palette(cfg.UI.ThemeCustom))
	fmt.Fprintf(stdout, "theme_name = %s\n", cfg.UI.ThemeName)
	fmt.Fprintf(stdout, "background = %s\n", palette.Background)
	fmt.Fprintf(stdout, "foreground = %s\n", palette.Foreground)
	fmt.Fprintf(stdout, "accent = %s\n", palette.Accent)
	fmt.Fprintf(stdout, "muted = %s\n", palette.Muted)
	fmt.Fprintf(stdout, "border = %s\n", palette.Border)
	fmt.Fprintf(stdout, "surface = %s\n", palette.Surface)
	fmt.Fprintf(stdout, "warning = %s\n", palette.Warning)
	fmt.Fprintf(stdout, "error = %s\n", palette.Error)
	fmt.Fprintf(stdout, "success = %s\n", palette.Success)
	return exitOK
}

type profileSetOptions struct {
	cfgPath string
	name    string
	colors  config.ThemeColors
}

// profileSetSynopsis heads `twi profile set --help` and its usage error.
const profileSetSynopsis = "profile set <name> [--config path] [--background '#rrggbb' --foreground '#rrggbb' --accent '#rrggbb' --muted '#rrggbb' --border '#rrggbb' --surface '#rrggbb' --warning '#rrggbb' --error '#rrggbb' --success '#rrggbb']"

func parseProfileSet(args []string, stdout, stderr io.Writer) (profileSetOptions, exitCode, bool) {
	var o profileSetOptions
	fs := flag.NewFlagSet("profile set", flag.ContinueOnError)
	parse.SetUsage(fs, profileSetSynopsis)
	parse.AddConfig(fs, &o.cfgPath)
	fs.StringVar(&o.colors.Background, "background", "", "custom theme background hex (only used with the 'custom' profile)")
	fs.StringVar(&o.colors.Foreground, "foreground", "", "custom theme foreground hex")
	fs.StringVar(&o.colors.Accent, "accent", "", "custom theme accent hex")
	fs.StringVar(&o.colors.Muted, "muted", "", "custom theme muted hex")
	fs.StringVar(&o.colors.Border, "border", "", "custom theme border hex")
	fs.StringVar(&o.colors.Surface, "surface", "", "custom theme surface hex")
	fs.StringVar(&o.colors.Warning, "warning", "", "custom theme warning hex")
	fs.StringVar(&o.colors.Error, "error", "", "custom theme error hex")
	fs.StringVar(&o.colors.Success, "success", "", "custom theme success hex")
	// The theme name is positional and flags may come before or after it:
	// parse the leading flags, take the name, then parse what follows it.
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return o, parse.Exit(err), false
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "Usage: twi "+profileSetSynopsis)
		return o, exitUsage, false
	}
	o.name = strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	if err := parse.Flags(fs, fs.Args()[1:], stdout, stderr); err != nil {
		return o, parse.Exit(err), false
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected profile set argument %q\n", fs.Arg(0))
		return o, exitUsage, false
	}
	if o.name != theme.ThemeCustom {
		if _, ok := theme.Presets()[o.name]; !ok {
			fmt.Fprintf(stderr, "unknown theme %q; run `twi profile list` for available names\n", o.name)
			return o, exitUsage, false
		}
	}
	return o, exitOK, true
}

func runProfileSet(environ, args []string, stdout, stderr io.Writer) exitCode {
	o, code, ok := parseProfileSet(args, stdout, stderr)
	if !ok {
		return code
	}

	// profile set edits the config file, so it loads the file alone: loading
	// the env-merged config and writing it back would snapshot unrelated
	// env-only values into config.toml.
	cfg, err := config.LoadFileOnly(environ, config.Overrides{ConfigPath: o.cfgPath})
	if err != nil {
		parse.ReportConfigError(stderr, err)
		return exitInternal
	}
	cfg.UI.ThemeName = o.name
	if o.name == theme.ThemeCustom {
		if err := applyCustomThemeFlags(&cfg.UI.ThemeCustom, o.colors); err != nil {
			fmt.Fprintln(stderr, err)
			return exitUsage
		}
	}

	if err := config.WriteNonSecretFile(cfg.Path, cfg); err != nil {
		fmt.Fprintf(stderr, "save theme: %s\n", config.RedactDisplayValue(err.Error()))
		return exitInternal
	}
	fmt.Fprintf(stdout, "theme set to %s\n", o.name)
	return exitOK
}

func applyCustomThemeFlags(dst *config.ThemeColors, src config.ThemeColors) error {
	return applyColorFlags([]colorFlag{
		{"background", &dst.Background, src.Background},
		{"foreground", &dst.Foreground, src.Foreground},
		{"accent", &dst.Accent, src.Accent},
		{"muted", &dst.Muted, src.Muted},
		{"border", &dst.Border, src.Border},
		{"surface", &dst.Surface, src.Surface},
		{"warning", &dst.Warning, src.Warning},
		{"error", &dst.Error, src.Error},
		{"success", &dst.Success, src.Success},
	})
}

// colorFlag ties a `profile set` color flag to the custom-theme field it sets.
type colorFlag struct {
	name  string
	dst   *string
	value string
}

// applyColorFlags stores every non-empty flag value in its field as #rrggbb.
// It accepts exactly what the theme parser accepts and returns an error
// naming the first flag whose value the parser rejects.
func applyColorFlags(flags []colorFlag) error {
	for _, color := range flags {
		if strings.TrimSpace(color.value) == "" {
			continue
		}
		hex, ok := theme.NormalizeHex(color.value)
		if !ok {
			return fmt.Errorf("--%s must be a hex color (#rgb or #rrggbb), got %q", color.name, color.value)
		}
		*color.dst = hex
	}
	return nil
}
