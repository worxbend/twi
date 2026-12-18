package account

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// loginCallbackServerTimeout bounds every read, write and idle keep-alive on
// the loopback callback server, so a stalled local client cannot hold it open.
const loginCallbackServerTimeout = 10 * time.Second

// CallbackWaiter serves the OAuth redirect on the loopback address
// and hands exactly one callback whose state matches expectedState to Wait.
// Requests with any other state are rejected without taking the slot, so a
// local process or web page cannot block or hijack the real redirect.
type CallbackWaiter struct {
	server          *http.Server
	expectedState   secret.Secret
	callbackHost    string
	callbackPath    string
	done            chan url.Values
	errs            chan error
	serveDone       chan struct{}
	shutdownTimeout time.Duration

	closeOnce sync.Once
	closeErr  error
}

// NewCallbackWaiter starts listening before the browser opens. It
// takes the login's state up front because Twitch may redirect at once when
// the user has already authorized the app.
func NewCallbackWaiter(rawRedirectURI string, expectedState secret.Secret) (*CallbackWaiter, error) {
	// An empty expected state would make an empty received state match.
	if !expectedState.Present() {
		return nil, errors.New("OAuth callback requires the login state")
	}
	parsed, err := validateLocalLoginRedirectURI(rawRedirectURI)
	if err != nil {
		return nil, err
	}

	listener, err := net.Listen("tcp", net.JoinHostPort(parsed.Hostname(), parsed.Port()))
	if err != nil {
		return nil, fmt.Errorf("listen on OAuth callback address: %w", err)
	}
	return newCallbackWaiterOn(listener, parsed, expectedState, nil), nil
}

// newCallbackWaiterOn serves the callback on listener, which must already be
// bound to the host and port of parsed, the validated redirect URI. The
// waiter owns listener from here on. connState, when not nil, becomes the
// server's ConnState hook; it is set before Serve starts, so it sees every
// connection.
func newCallbackWaiterOn(listener net.Listener, parsed *url.URL, expectedState secret.Secret, connState func(net.Conn, http.ConnState)) *CallbackWaiter {
	waiter := &CallbackWaiter{
		expectedState:   expectedState,
		callbackHost:    parsed.Host,
		callbackPath:    parsed.EscapedPath(),
		done:            make(chan url.Values, 1),
		errs:            make(chan error, 1),
		serveDone:       make(chan struct{}),
		shutdownTimeout: time.Second,
	}

	waiter.server = &http.Server{
		Handler:           http.HandlerFunc(waiter.serveCallback),
		MaxHeaderBytes:    8 << 10,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       loginCallbackServerTimeout,
		WriteTimeout:      loginCallbackServerTimeout,
		IdleTimeout:       loginCallbackServerTimeout,
		ConnState:         connState,
	}
	go func() {
		defer close(waiter.serveDone)
		if err := waiter.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			select {
			case waiter.errs <- err:
			default:
			}
		}
	}()
	return waiter
}

func (w *CallbackWaiter) serveCallback(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Set("Cache-Control", "no-store")
	rw.Header().Set("Referrer-Policy", "no-referrer")
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("X-Frame-Options", "DENY")
	rw.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	switch {
	case r.Method != http.MethodGet:
		http.Error(rw, "method not allowed", http.StatusMethodNotAllowed)
		return
	case r.URL.EscapedPath() != w.callbackPath:
		http.NotFound(rw, r)
		return
	case !strings.EqualFold(r.Host, w.callbackHost):
		// DNS-rebinding hygiene: the redirect always names the configured host.
		http.Error(rw, "unexpected host", http.StatusBadRequest)
		return
	}

	query := r.URL.Query()
	if !w.stateMatches(query.Get("state")) {
		http.Error(rw, "invalid OAuth state", http.StatusBadRequest)
		return
	}
	select {
	case w.done <- query:
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(rw, "twi received the Twitch login callback. You can return to the terminal.")
	default:
		http.Error(rw, "callback already received", http.StatusConflict)
	}
}

func (w *CallbackWaiter) stateMatches(received string) bool {
	return subtle.ConstantTimeCompare([]byte(received), []byte(w.expectedState.Reveal())) == 1
}

// Wait blocks until a callback carrying the expected OAuth state arrives,
// the loopback server fails, or ctx ends.
func (w *CallbackWaiter) Wait(ctx context.Context) (auth.LoginCallback, error) {
	select {
	case query := <-w.done:
		return auth.LoginCallbackFromQuery(query, w.expectedState), nil
	case err := <-w.errs:
		return auth.LoginCallback{}, err
	case <-ctx.Done():
		return auth.LoginCallback{}, ctx.Err()
	}
}

// Close shuts down the loopback callback server and waits for its serve
// goroutine to exit. It is safe to call more than once.
func (w *CallbackWaiter) Close() error {
	w.closeOnce.Do(func() {
		timeout := w.shutdownTimeout
		if timeout <= 0 {
			timeout = time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := w.server.Shutdown(ctx)
		if err != nil {
			err = errors.Join(err, w.server.Close())
		}
		<-w.serveDone
		w.closeErr = err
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
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, errors.New("redirect URI must not include a query string or fragment")
	}
	host := strings.ToLower(strings.Trim(parsed.Hostname(), "[]"))
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return nil, errors.New("redirect URI host must be localhost, 127.0.0.1, or ::1")
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("redirect URI must include an explicit localhost port between 1 and 65535")
	}
	if strings.TrimSpace(parsed.EscapedPath()) == "" || parsed.EscapedPath() == "/" {
		return nil, errors.New("redirect URI must include a callback path")
	}
	return parsed, nil
}
