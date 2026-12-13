package account

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
)

type Wizard struct {
	reader *bufio.Reader
	stdout io.Writer
}

func (w Wizard) Run(cfg *config.Config, defaultAction setupCredentialAction) (setupCredentialAction, error) {
	fmt.Fprintln(w.stdout, "twi setup")
	fmt.Fprintf(w.stdout, "Config file: %s\n", config.RedactDisplayValue(cfg.Path))
	fmt.Fprintln(w.stdout, "Setup writes non-secret settings only. It never asks for OAuth tokens or client secrets.")

	username, err := w.promptText("Twitch username", cfg.Twitch.Username)
	if err != nil {
		return "", err
	}
	cfg.Twitch.Username = username

	clientID, err := w.promptText("Twitch app client ID", cfg.Twitch.ClientID)
	if err != nil {
		return "", err
	}
	cfg.Twitch.ClientID = clientID

	channels, err := w.PromptChannels("Default channels", cfg.Chat.DefaultChannels)
	if err != nil {
		return "", err
	}
	cfg.Chat.DefaultChannels = channels

	avatarMode, err := w.promptEnum("Avatar mode", string(cfg.UI.AvatarMode), setupAvatarModes)
	if err != nil {
		return "", err
	}
	cfg.UI.AvatarMode = config.AvatarMode(avatarMode)

	animationMode, err := w.promptEnum("Animation mode", string(cfg.UI.AnimationMode), setupAnimationModes)
	if err != nil {
		return "", err
	}
	cfg.UI.AnimationMode = display.MotionMode(animationMode)

	enableMouse, err := w.promptBool("Enable mouse", cfg.UI.EnableMouse)
	if err != nil {
		return "", err
	}
	cfg.UI.EnableMouse = enableMouse

	action, err := w.promptCredentialAction(defaultAction)
	if err != nil {
		return "", err
	}
	return action, nil
}

func (w Wizard) promptText(label, current string) (string, error) {
	fmt.Fprintf(w.stdout, "%s [%s]: ", label, current)
	value, err := w.readLine()
	if err != nil {
		return "", err
	}
	if value == "" {
		return strings.TrimSpace(current), nil
	}
	return strings.TrimSpace(value), nil
}

func (w Wizard) PromptChannels(label string, current []string) ([]string, error) {
	defaultValue := strings.Join(current, ",")
	for {
		fmt.Fprintf(w.stdout, "%s [%s]: ", label, defaultValue)
		value, err := w.readLine()
		if err != nil {
			return nil, err
		}
		channels, err := parse.ParseChannels(strings.Split(cmp.Or(value, defaultValue), ","))
		invalid, ok := errors.AsType[parse.InvalidChannelError](err)
		if !ok {
			return channels, err
		}
		fmt.Fprintf(w.stdout, "Invalid channel %q. Enter Twitch logins separated by commas.\n", config.RedactDisplayValue(invalid.Channel()))
	}
}

func (w Wizard) promptBool(label string, current bool) (bool, error) {
	defaultValue := "n"
	if current {
		defaultValue = "y"
	}
	for {
		fmt.Fprintf(w.stdout, "%s (y/n) [%s]: ", label, defaultValue)
		value, err := w.readLine()
		if err != nil {
			return false, err
		}
		if value == "" {
			return current, nil
		}
		switch strings.ToLower(value) {
		case "y", "yes", "true", "1", "on":
			return true, nil
		case "n", "no", "false", "0", "off":
			return false, nil
		default:
			fmt.Fprintln(w.stdout, "Choose y or n.")
		}
	}
}

func (w Wizard) promptEnum(label, current string, allowed []string) (string, error) {
	current = strings.ToLower(strings.TrimSpace(current))
	currentAllowed := slices.Contains(allowed, current)
	for {
		if currentAllowed {
			fmt.Fprintf(w.stdout, "%s (%s) [%s]: ", label, strings.Join(allowed, "/"), current)
		} else {
			fmt.Fprintf(w.stdout, "%s (%s): ", label, strings.Join(allowed, "/"))
		}
		value, err := w.readLine()
		if err != nil {
			return "", err
		}
		if value == "" {
			if currentAllowed {
				return current, nil
			}
			w.printChooseOneOf(allowed)
			continue
		}
		value = strings.ToLower(strings.TrimSpace(value))
		if slices.Contains(allowed, value) {
			return value, nil
		}
		w.printChooseOneOf(allowed)
	}
}

func (w Wizard) promptCredentialAction(current setupCredentialAction) (setupCredentialAction, error) {
	if current == "" {
		current = CredentialSkip
	}
	allowed := []string{string(CredentialSkip), string(CredentialLogin), string(CredentialDryRun)}
	value, err := w.promptEnum("Credential setup", string(current), allowed)
	if err != nil {
		return "", err
	}
	return setupCredentialAction(value), nil
}

func (w Wizard) printChooseOneOf(allowed []string) {
	fmt.Fprintf(w.stdout, "Choose one of: %s.\n", strings.Join(allowed, ", "))
}

func (w Wizard) readLine() (string, error) {
	line, err := w.reader.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) && line != "" {
			return strings.TrimSpace(line), nil
		}
		return "", err
	}
	return strings.TrimSpace(line), nil
}
