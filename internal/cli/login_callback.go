package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/auth"
)

type loginCallbackWaiter interface {
	Wait(context.Context, auth.Secret) (auth.LoginCallback, error)
	Close() error
}

type localLoginCallbackWaiter struct {
	server *http.Server
	done   chan string
	errs   chan error

	closeOnce sync.Once
	closeErr  error
}

func newLocalLoginCallbackWaiter(rawRedirectURI string) (*localLoginCallbackWaiter, error) {
	parsed, err := validateLocalLoginRedirectURI(rawRedirectURI)
	if err != nil {
		return nil, err
	}

	listener, err := net.Listen("tcp", net.JoinHostPort(parsed.Hostname(), parsed.Port()))
	if err != nil {
		return nil, fmt.Errorf("listen on OAuth callback address: %w", err)
	}

	waiter := &localLoginCallbackWaiter{
		done: make(chan string, 1),
		errs: make(chan error, 1),
	}

	mux := http.NewServeMux()
	mux.HandleFunc(parsed.EscapedPath(), func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.EscapedPath() != parsed.EscapedPath() {
			http.NotFound(w, r)
			return
		}

		rawCallbackURL := "http://" + r.Host + r.URL.RequestURI()
		select {
		case waiter.done <- rawCallbackURL:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprintln(w, "twi received the Twitch login callback. You can return to the terminal.")
		default:
			http.Error(w, "callback already received", http.StatusConflict)
		}
	})

	waiter.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := waiter.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			select {
			case waiter.errs <- err:
			default:
			}
		}
	}()
	return waiter, nil
}

func (w *localLoginCallbackWaiter) Wait(ctx context.Context, expectedState auth.Secret) (auth.LoginCallback, error) {
	select {
	case rawCallbackURL := <-w.done:
		request, err := http.NewRequest(http.MethodGet, rawCallbackURL, nil)
		if err != nil {
			return auth.LoginCallback{}, fmt.Errorf("parse OAuth callback: %w", err)
		}
		return auth.LoginCallbackFromRequest(request, expectedState), nil
	case err := <-w.errs:
		return auth.LoginCallback{}, err
	case <-ctx.Done():
		return auth.LoginCallback{}, ctx.Err()
	}
}

func (w *localLoginCallbackWaiter) Close() error {
	w.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		w.closeErr = w.server.Shutdown(ctx)
	})
	return w.closeErr
}

func validateLocalLoginRedirectURI(rawRedirectURI string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawRedirectURI))
	if err != nil {
		return nil, fmt.Errorf("parse redirect URI: %w", err)
	}
	if parsed.Scheme != "http" {
		return nil, errors.New("redirect URI must use http with localhost or 127.0.0.1")
	}
	if parsed.User != nil {
		return nil, errors.New("redirect URI must not include user info")
	}
	host := strings.ToLower(strings.Trim(parsed.Hostname(), "[]"))
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return nil, errors.New("redirect URI host must be localhost, 127.0.0.1, or ::1")
	}
	if parsed.Port() == "" {
		return nil, errors.New("redirect URI must include an explicit localhost port")
	}
	if strings.TrimSpace(parsed.EscapedPath()) == "" || parsed.EscapedPath() == "/" {
		return nil, errors.New("redirect URI must include a callback path")
	}
	return parsed, nil
}
