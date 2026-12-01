package account

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/paths"
)

// openBrowser hands targetURL to $BROWSER, open or xdg-open.
//
// security: accepted risk (SEC-008, SEC-020). The authorization URL, state
// included, travels on the browser command's argv, which other local users
// can read from /proc/<pid>/cmdline. xdg-open, open and $BROWSER take the URL
// only on argv, so there is no portable alternative. A local user who reads
// the state could race the real redirect with their own code and get their
// account saved (login CSRF). twi prints the logged-in user on success, so
// the victim can see it and log in again.
func OpenBrowser(ctx context.Context, environ []string, grace time.Duration, targetURL string) error {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return errors.New("authorization URL is empty")
	}

	var candidates [][]string
	browser, _ := paths.FromEnviron(environ).LookupEnv("BROWSER")
	if browser = strings.TrimSpace(browser); browser != "" {
		candidates = append(candidates, append(strings.Fields(browser), targetURL))
	}

	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates, []string{"open", targetURL})
	default:
		candidates = append(candidates, []string{"xdg-open", targetURL})
	}

	var attempted []string
	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate[0])
		if err != nil {
			attempted = append(attempted, candidate[0])
			continue
		}
		// Not exec.CommandContext: the browser belongs to the user and must
		// outlive the login context, so ctx only bounds the wait below.
		cmd := exec.Command(path, candidate[1:]...)
		detachBrowserProcess(cmd)
		if err := cmd.Start(); err != nil {
			return err
		}
		// The goroutine reports a quick failure inside the grace period and
		// later reaps the browser, so it never lingers as a zombie.
		waitErr := make(chan error, 1)
		go func() { waitErr <- cmd.Wait() }()
		select {
		case err := <-waitErr:
			if err != nil {
				return fmt.Errorf("browser command %s: %w", candidate[0], err)
			}
			return nil
		case <-time.After(grace):
			// Still running: it is a real browser holding the window open.
			return nil
		case <-ctx.Done():
			// The login context ended; the callback wait reports that error.
			return nil
		}
	}
	if len(attempted) == 0 {
		return errors.New("automatic browser opening is not supported in this environment")
	}
	return fmt.Errorf("automatic browser opening is not supported in this environment; tried %s", strings.Join(attempted, ", "))
}
