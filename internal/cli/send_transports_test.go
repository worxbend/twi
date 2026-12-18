package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/producer"
)

// Test adapters: each turns a closure into the producer port it names.
type resolveFunc func(context.Context, string) (string, error)
type sendFunc func(context.Context, producer.Request) (producer.Acknowledgement, error)
type permitFunc func(context.Context, string, string, producer.Role) error

func (f resolveFunc) Resolve(ctx context.Context, login string) (string, error) { return f(ctx, login) }
func (f sendFunc) Send(ctx context.Context, request producer.Request) (producer.Acknowledgement, error) {
	return f(ctx, request)
}
func (f permitFunc) PermitRole(ctx context.Context, account, channel string, role producer.Role) error {
	return f(ctx, account, channel, role)
}

type transportAuth struct{}

func (transportAuth) ValidateIfDue(context.Context) error { return nil }
func (transportAuth) Refresh(context.Context) error       { return nil }
func (transportAuth) Identity() auth.TokenIdentity {
	return auth.TokenIdentity{UserID: "sender", Login: "bot"}
}
func TestIRCAutomationActionUsesUnconfirmedOutcome(t *testing.T) {
	t.Parallel()
	runner := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=fake-client", "TWI_TWITCH_OAUTH_TOKEN=fake-token")
	requests := 0
	runner.openDelivery = func(_ context.Context, _ config.Config, _ credentials.Resolution, settings DeliverySettings) (*producer.Service, error) {
		if settings.Transport != "irc" || settings.Auth != "user" {
			t.Fatalf("wrong transport settings=%+v", settings)
		}
		return producer.New(producer.Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: transportAuth{}, AllowAction: true, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }), Quota: permitFunc(func(context.Context, string, string, producer.Role) error { return nil }), Sender: sendFunc(func(_ context.Context, request producer.Request) (producer.Acknowledgement, error) {
			requests++
			if request.Text != " waves " || !request.Action || request.Channel.String() != "alpha" {
				t.Fatalf("changed action=%+v", request)
			}
			return producer.Acknowledgement{Unconfirmed: true}, nil
		})})
	}
	var stdout, stderr bytes.Buffer
	code := runner.RunContext(context.Background(), []string{"produce", "-t", "alpha", "--transport", "irc", "--action", "-m", " waves "}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 || requests != 1 {
		t.Fatalf("code=%d sends=%d stderr=%s", code, requests, stderr.String())
	}
	var receipt map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt["status"] != "unconfirmed" || receipt["message_id"] != "" || receipt["transport"] != "irc" {
		t.Fatalf("false acceptance receipt=%v", receipt)
	}
}
func TestAppSendIsolationAndActionConflictsBeforeNetwork(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"produce", "-t", "alpha", "--auth", "app", "-m", "hi"}, {"produce", "-t", "alpha", "--sender", "bot", "-m", "hi"}, {"produce", "-t", "alpha", "--shared-chat", "source", "-m", "hi"}, {"produce", "-t", "alpha", "--auth", "app", "--sender", "bot", "--transport", "irc", "-m", "hi"}, {"produce", "-t", "alpha", "--action", "-m", "hi"}} {
		var stdout, stderr bytes.Buffer
		runner := newTestRunner(t)
		runner.openDelivery = func(context.Context, config.Config, credentials.Resolution, DeliverySettings) (*producer.Service, error) {
			t.Fatal("network factory reached on usage error")
			return nil, nil
		}
		if code := runner.RunContext(context.Background(), args, strings.NewReader(""), &stdout, &stderr); code != 2 {
			t.Fatalf("args=%v code=%d error=%s", args, code, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	dryRun := Process{Args: []string{"produce", "-t", "alpha", "--auth", "app", "--sender", "bot", "--dry-run", "-m", "hello"}, Environ: os.Environ(), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}
	if code := New(testDependencies()).RunContext(context.Background(), dryRun); code != 0 {
		t.Fatalf("app dry-run=%d %s", code, stderr.String())
	}
	var receipt map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt["for_source_only"] != true || receipt["authorization"] != "app" || receipt["status"] != "validated" {
		t.Fatalf("isolation receipt=%v", receipt)
	}
}
