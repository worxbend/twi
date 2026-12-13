package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

func TestIndependentCommandDependencies(t *testing.T) {
	t.Parallel()
	for i := range 16 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			marker := fmt.Sprintf("invocation-%d", i)
			r.buildDoctorReport = func(context.Context, config.Config, error) doctor.Report {
				return doctor.Report{Checks: []doctor.Check{{Name: marker}}}
			}
			var stdout, stderr bytes.Buffer
			if code := r.RunContext(context.Background(), []string{"doctor"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
				t.Fatalf("code=%d stderr=%s", code, stderr.String())
			}
			if !strings.Contains(stdout.String(), marker) {
				t.Fatalf("dependency escaped invocation: %s", stdout.String())
			}
		})
	}
}

func TestRunnerFactoriesReturnUntypedNilOnError(t *testing.T) {
	t.Parallel()
	r := newRunner(Dependencies{
		NewChatTransport: func(config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution) livechat.ChatTransportFactory {
			return func(context.Context) (twitch.ChatClient, error) {
				return nil, errors.New("transport unavailable")
			}
		},
	}, nil)

	source, err := r.newChatSource(context.Background(), config.Default(), nil, debuglog.Logger{}, credentials.Resolution{}, nil)
	if err == nil || source != nil {
		t.Fatalf("newChatSource(nil transport) = (%#v, %v), want untyped nil interface and error", source, err)
	}
	waiter, err := r.newLoginCallbackWaiter("http://127.0.0.1:8080/callback", secret.NewSecret(""))
	if err == nil || waiter != nil {
		t.Fatalf("newLoginCallbackWaiter(empty state) = (%#v, %v), want untyped nil interface and error", waiter, err)
	}
}
