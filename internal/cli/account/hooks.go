package account

import (
	"context"
	"io"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
)

// Hooks are the runner seams these commands call. cli fills them when the
// command starts, so a test replacement made before Run is the one that runs.
type Hooks struct {
	Environ           []string
	Store             func(account string) (credentials.Store, error)
	Lock              func(ctx context.Context, store credentials.Store, action func() error) error
	ListAccounts      func(paths.Env) ([]string, []error, error)
	Revoke            auth.TokenEndpoint
	NewLoginFlow      func() auth.LoginFlow
	NewDeviceFlow     func() auth.DeviceLoginFlow
	NewLoginContext   func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	NewCallbackWaiter func(redirectURI string, state secret.Secret) (credentials.CallbackWaiter, error)
	OpenBrowser       func(context.Context, string) error
}

// Invocation is one command's arguments after its name, and its streams.
type Invocation struct {
	Args           []string
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}
