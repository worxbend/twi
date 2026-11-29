package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

// runProfile implements `twi profile list|show|set <name>`, the theme
// management surface documented alongside the Ctrl+T settings view.
func runProfile(environ, args []string, stdout, stderr io.Writer) exitCode {
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(stdout, "usage: twi profile list|show|set <name>")
		return exitOK
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: twi profile list|show|set <name>")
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
	cfgPath, code, ok := parseConfigPathFlag("profile list", args, stderr)
	if !ok {
		return code
	}
	cfg, ok := loadConfigOrReport(environ, cfgPath, stderr)
	if !ok {
		return exitInternal
	}
	active := strings.ToLower(strings.TrimSpace(cfg.Features.ThemeName))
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
	cfgPath, code, ok := parseConfigPathFlag("profile show", args, stderr)
	if !ok {
		return code
	}
	cfg, ok := loadConfigOrReport(environ, cfgPath, stderr)
	if !ok {
		return exitInternal
	}
	palette := theme.Resolve(cfg.Features.ThemeName, theme.Palette(cfg.Features.ThemeCustom))
	fmt.Fprintf(stdout, "theme_name = %s\n", cfg.Features.ThemeName)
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

func runProfileSet(environ, args []string, stdout, stderr io.Writer) exitCode {
	fs := flag.NewFlagSet("profile set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var cfgPath string
	var background, foreground, accent, muted, border, surface, warning, errorColor, success string
	addConfigFlag(fs, &cfgPath)
	fs.StringVar(&background, "background", "", "custom theme background hex (only used with the 'custom' profile)")
	fs.StringVar(&foreground, "foreground", "", "custom theme foreground hex")
	fs.StringVar(&accent, "accent", "", "custom theme accent hex")
	fs.StringVar(&muted, "muted", "", "custom theme muted hex")
	fs.StringVar(&border, "border", "", "custom theme border hex")
	fs.StringVar(&surface, "surface", "", "custom theme surface hex")
	fs.StringVar(&warning, "warning", "", "custom theme warning hex")
	fs.StringVar(&errorColor, "error", "", "custom theme error hex")
	fs.StringVar(&success, "success", "", "custom theme success hex")
	// The theme name is positional and flags may come before or after it:
	// parse the leading flags, take the name, then parse what follows it.
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: twi profile set <name> [--background '#rrggbb' --foreground '#rrggbb' --accent '#rrggbb' --muted '#rrggbb' --border '#rrggbb' --surface '#rrggbb' --warning '#rrggbb' --error '#rrggbb' --success '#rrggbb']")
		return exitUsage
	}
	name := strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected profile set argument %q\n", fs.Arg(0))
		return exitUsage
	}

	if name != theme.ThemeCustom {
		if _, ok := theme.Presets()[name]; !ok {
			fmt.Fprintf(stderr, "unknown theme %q; run `twi profile list` for available names\n", name)
			return exitUsage
		}
	}

	// profile set edits the config file, so it loads the file alone: loading
	// the env-merged config and writing it back would snapshot unrelated
	// env-only values into config.toml.
	cfg, err := config.LoadFileOnly(environ, config.Overrides{ConfigPath: cfgPath})
	if err != nil {
		reportLoadConfigError(stderr, err)
		return exitInternal
	}
	cfg.Features.ThemeName = name
	if name == theme.ThemeCustom {
		colors := []colorFlag{
			{"background", &cfg.Features.ThemeCustom.Background, background},
			{"foreground", &cfg.Features.ThemeCustom.Foreground, foreground},
			{"accent", &cfg.Features.ThemeCustom.Accent, accent},
			{"muted", &cfg.Features.ThemeCustom.Muted, muted},
			{"border", &cfg.Features.ThemeCustom.Border, border},
			{"surface", &cfg.Features.ThemeCustom.Surface, surface},
			{"warning", &cfg.Features.ThemeCustom.Warning, warning},
			{"error", &cfg.Features.ThemeCustom.Error, errorColor},
			{"success", &cfg.Features.ThemeCustom.Success, success},
		}
		if err := applyColorFlags(colors); err != nil {
			fmt.Fprintln(stderr, err)
			return exitUsage
		}
	}

	if err := config.WriteNonSecretFile(cfg.Path, cfg); err != nil {
		fmt.Fprintf(stderr, "save theme: %s\n", config.RedactDisplayValue(err.Error()))
		return exitInternal
	}
	fmt.Fprintf(stdout, "theme set to %s\n", name)
	return exitOK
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
