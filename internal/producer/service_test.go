package producer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// Test adapters: each turns a closure into the producer port it names.
type resolveFunc func(context.Context, string) (string, error)
type sendFunc func(context.Context, Request) (Acknowledgement, error)
type permitFunc func(context.Context, string, string, Role) error
type proofFunc func(context.Context, string) (bool, error)

func (f resolveFunc) Resolve(ctx context.Context, login string) (string, error) { return f(ctx, login) }
func (f sendFunc) Send(ctx context.Context, request Request) (Acknowledgement, error) {
	return f(ctx, request)
}
func (f permitFunc) PermitRole(ctx context.Context, account, channel string, role Role) error {
	return f(ctx, account, channel, role)
}
func (f proofFunc) ModeratorProof(ctx context.Context, id string) (bool, error) { return f(ctx, id) }

type authorization struct {
	refreshes               int
	validateErr, refreshErr error
}

func (a *authorization) ValidateIfDue(context.Context) error { return a.validateErr }
func (a *authorization) Refresh(context.Context) error       { a.refreshes++; return a.refreshErr }
func (a *authorization) Identity() auth.TokenIdentity {
	return auth.TokenIdentity{Login: "account", UserID: "sender"}
}

func TestAcknowledgementAndAmbiguousSendContract(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name        string
		failure     error
		sent        bool
		wantStatus  string
		wantFailure Outcome
		wantCalls   int
	}{
		{"acknowledged", nil, true, "sent", OutcomeSent, 1},
		{"drop", nil, false, "rejected", OutcomeRejected, 1},
		{"ambiguous server error", sendFailure(twitch.ErrSendOutcomeUnknown), false, "unknown", OutcomeUnavailable, 1},
		{"definitive authorization failure", sendFailure(twitch.ErrSendRejected, twitch.ErrAuthFailed), false, "rejected", OutcomeAuthFailed, 2},
		{"forbidden sender is not refreshed", sendFailure(twitch.ErrSendRejected, twitch.ErrSendForbidden), false, "rejected", OutcomeAuthFailed, 1},
		{"bad request", sendFailure(twitch.ErrSendRejected), false, "rejected", OutcomeRejected, 1},
		{"rate rejection", sendFailure(twitch.ErrSendRejected), false, "rejected", OutcomeRejected, 1},
		{"unclassified transport failure", errors.New("safe upstream error"), false, "unknown", OutcomeUnavailable, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			auth := &authorization{}
			calls, permits := 0, 0
			service, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: auth, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "broadcaster", nil }), Quota: permitFunc(func(context.Context, string, string, Role) error { permits++; return nil }), Sender: sendFunc(func(_ context.Context, request Request) (Acknowledgement, error) {
				calls++
				if request.BroadcasterID != "broadcaster" || request.SenderID != "sender" || request.Reply != "parent" {
					t.Fatalf("routing=%+v", request)
				}
				return Acknowledgement{MessageID: "message", Sent: test.sent, DropReason: &automation.DropReason{Code: "automod"}}, test.failure
			})})
			if err != nil {
				t.Fatal(err)
			}
			receipt, failure := service.Deliver(context.Background(), Message{Channel: "#Alpha", Text: "hello", Reply: "parent"})
			if receipt.Status != test.wantStatus || failure != test.wantFailure || calls != test.wantCalls || permits != 1 {
				t.Fatalf("receipt=%+v failure=%d calls=%d permits=%d", receipt, failure, calls, permits)
			}
		})
	}
}

// sendFailure builds a sender error carrying the given twitch send classes.
func sendFailure(classes ...error) error {
	return fmt.Errorf("safe upstream error: %w", errors.Join(classes...))
}

// A failed refresh after a definitive authorization failure ends the send with
// the refresh error's class: it is not retried and the receipt is rejected.
func TestFailedRefreshReportsTheRefreshError(t *testing.T) {
	t.Parallel()
	auth := &authorization{refreshErr: storeFailure{}}
	calls := 0
	service, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: auth, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "broadcaster", nil }), Quota: permitFunc(func(context.Context, string, string, Role) error { return nil }), Sender: sendFunc(func(context.Context, Request) (Acknowledgement, error) {
		calls++
		return Acknowledgement{}, sendFailure(twitch.ErrSendRejected, twitch.ErrAuthFailed)
	})})
	if err != nil {
		t.Fatal(err)
	}
	receipt, failure := service.Deliver(context.Background(), Message{Channel: "alpha", Text: "hello"})
	if receipt.Status != "rejected" || failure != OutcomeLocalFailure || calls != 1 || auth.refreshes != 1 || receipt.DropReason == nil || receipt.DropReason.Code != "send_rejected" {
		t.Fatalf("receipt=%+v failure=%d calls=%d refreshes=%d", receipt, failure, calls, auth.refreshes)
	}
}
func TestDeniedQuotaCannotSend(t *testing.T) {
	t.Parallel()
	service, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: &authorization{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "channel", nil }), Quota: permitFunc(func(context.Context, string, string, Role) error { return ErrLimited }), Sender: sendFunc(func(context.Context, Request) (Acknowledgement, error) {
		t.Fatal("send bypassed quota")
		return Acknowledgement{}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	receipt, code := service.Deliver(context.Background(), Message{Channel: "alpha", Text: "hello"})
	if code != OutcomeRejected || receipt.DropReason.Code != "rate_limited" {
		t.Fatalf("receipt=%+v code=%d", receipt, code)
	}
}
func TestAuthorizationFailureCannotResolveOrSend(t *testing.T) {
	t.Parallel()
	service, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: &authorization{validateErr: twitch.ErrAuthFailed}, Resolver: resolveFunc(func(context.Context, string) (string, error) {
		t.Fatal("identity lookup before authorization")
		return "", nil
	}), Quota: permitFunc(func(context.Context, string, string, Role) error {
		t.Fatal("quota before authorization")
		return nil
	}), Sender: sendFunc(func(context.Context, Request) (Acknowledgement, error) {
		t.Fatal("send before authorization")
		return Acknowledgement{}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	_, code := service.Deliver(context.Background(), Message{Channel: "alpha", Text: "hello"})
	if code != OutcomeAuthFailed {
		t.Fatalf("code=%d", code)
	}
}

func TestQuotaRoleRequiresResolvedBroadcasterIdentity(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, id string
		role     Role
	}{{"own broadcaster", "sender", RoleBroadcaster}, {"other broadcaster", "other", RoleNormal}} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			service, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: &authorization{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return test.id, nil }), Quota: permitFunc(func(_ context.Context, account, channel string, role Role) error {
				calls++
				if account != "account" || channel != "selected" || role != test.role {
					t.Fatalf("reservation account=%s channel=%s role=%s", account, channel, role)
				}
				return nil
			}), Sender: sendFunc(func(context.Context, Request) (Acknowledgement, error) {
				return Acknowledgement{Sent: true}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			_, code := service.Deliver(context.Background(), Message{Channel: "selected", Text: "hello"})
			if code != OutcomeSent || calls != 1 {
				t.Fatalf("code=%d permits=%d", code, calls)
			}
		})
	}
}

func TestModeratorQuotaRequiresFreshPositiveProof(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		verified bool
		err      error
		want     Role
	}{{"verified", true, nil, RoleModerator}, {"scope only", false, nil, RoleNormal}, {"failed lookup", true, errors.New("unavailable"), RoleNormal}} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			proofCalls := 0
			service, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: &authorization{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "other-broadcaster", nil }), RoleProof: proofFunc(func(_ context.Context, id string) (bool, error) {
				proofCalls++
				if id != "other-broadcaster" {
					t.Fatal(id)
				}
				return test.verified, test.err
			}), Quota: permitFunc(func(_ context.Context, account, channel string, role Role) error {
				if role != test.want {
					t.Fatalf("role=%s want=%s", role, test.want)
				}
				return nil
			}), Sender: sendFunc(func(context.Context, Request) (Acknowledgement, error) {
				return Acknowledgement{Sent: true}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, code := service.Deliver(context.Background(), Message{Channel: "alpha", Text: "hello"}); code != OutcomeSent {
					t.Fatal(code)
				}
			}
			if proofCalls != 2 {
				t.Fatalf("cached stale role proof: calls=%d", proofCalls)
			}
		})
	}
}

// TestDeliverChannelValidationKeepsItsContract pins the channel rules of
// Deliver (ARCH-017): an invalid login is exit 2 with its wording and never
// reaches the sender, and a valid one reaches it in canonical form.
func TestDeliverChannelValidationKeepsItsContract(t *testing.T) {
	t.Parallel()
	var sentTo []string
	service, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: &authorization{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "broadcaster", nil }), Quota: permitFunc(func(context.Context, string, string, Role) error { return nil }), Sender: sendFunc(func(_ context.Context, request Request) (Acknowledgement, error) {
		sentTo = append(sentTo, fmt.Sprint(request.Channel))
		return Acknowledgement{MessageID: "message", Sent: true}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	receipt, failure := service.Deliver(context.Background(), Message{Channel: "bad name!", Text: "hello"})
	if failure != OutcomeInvalid || receipt.DropReason == nil || receipt.DropReason.Code != "invalid_channel" || receipt.DropReason.Message != "invalid channel login" {
		t.Fatalf("invalid channel: failure=%d receipt=%+v", failure, receipt)
	}
	receipt, failure = service.Deliver(context.Background(), Message{Channel: " #Alpha ", Text: "hello"})
	if failure != OutcomeSent || receipt.Channel.Login != "alpha" || len(sentTo) != 1 || sentTo[0] != "alpha" {
		t.Fatalf("valid channel: failure=%d receipt=%+v sent=%v", failure, receipt, sentTo)
	}
}

// TestDeliverValidationKeepsItsMessages pins the input rules Deliver applies
// before any port (CLI-012): each is OutcomeInvalid with its wording,
// checked in this order.
func TestDeliverValidationKeepsItsMessages(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, text, reply string
		action, allow     bool
		want              string
	}{
		{name: "action not allowed", text: "hi", action: true, want: "action unsupported by selected sender"},
		{name: "action over the framed limit", text: strings.Repeat("a", 492), action: true, allow: true, want: "IRC action exceeds 491-character framed limit"},
		{name: "oversized reply", text: "hi", reply: strings.Repeat("r", 513), want: "invalid reply identifier"},
		{name: "reply before text", text: " ", reply: "a\u0007b", want: "invalid reply identifier"},
		{name: "control in text", text: "a\u0007b", want: "message contains forbidden control"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			service, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, AllowAction: tt.allow, Auth: &authorization{}, Resolver: resolveFunc(func(context.Context, string) (string, error) {
				t.Fatal("resolve before validation")
				return "", nil
			}), Quota: permitFunc(func(context.Context, string, string, Role) error { return nil }), Sender: sendFunc(func(context.Context, Request) (Acknowledgement, error) {
				t.Fatal("send before validation")
				return Acknowledgement{}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}

			receipt, code := service.Deliver(context.Background(), Message{Channel: "alpha", Text: tt.text, Reply: tt.reply, Action: tt.action})

			if code != OutcomeInvalid || receipt.DropReason == nil || receipt.DropReason.Code != "invalid_input" || receipt.DropReason.Message != tt.want {
				t.Fatalf("code=%d receipt=%+v; want 2 invalid_input %q", code, receipt, tt.want)
			}
		})
	}
}

// The receipt names the broadcaster only once it is resolved: a failed
// lookup leaves the ID empty, a refused destination keeps it.
func TestReceiptChannelIDFollowsResolution(t *testing.T) {
	t.Parallel()
	never := sendFunc(func(context.Context, Request) (Acknowledgement, error) {
		t.Fatal("send after a refusal")
		return Acknowledgement{}, nil
	})
	allow := permitFunc(func(context.Context, string, string, Role) error { return nil })
	unresolved, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: &authorization{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "", errors.New("down") }), Quota: allow, Sender: never})
	if err != nil {
		t.Fatal(err)
	}
	refused, err := New(Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: &authorization{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }), Quota: allow, Sender: never,
		AuthorizeDestination: func(context.Context, string) error { return twitch.ErrAuthFailed }})
	if err != nil {
		t.Fatal(err)
	}

	lookup, lookupOutcome := unresolved.Deliver(context.Background(), Message{Channel: "#Alpha", Text: "hi"})
	denied, deniedOutcome := refused.Deliver(context.Background(), Message{Channel: "#Alpha", Text: "hi"})

	if lookupOutcome != OutcomeUnavailable || lookup.Channel != (automation.Channel{Login: "alpha"}) || lookup.DropReason.Code != "channel_unavailable" {
		t.Fatalf("failed lookup: outcome=%d receipt=%+v", lookupOutcome, lookup)
	}
	if deniedOutcome != OutcomeAuthFailed || denied.Channel != (automation.Channel{Login: "alpha", ID: "room"}) || denied.DropReason.Code != "app_authorization_failed" {
		t.Fatalf("refused destination: outcome=%d receipt=%+v", deniedOutcome, denied)
	}
}

// New takes its timeouts from the caller, which owns their defaults: a zero
// or negative one is a wiring error, not a request for a built-in default.
func TestNewRequiresPositiveTimeouts(t *testing.T) {
	t.Parallel()
	ports := Config{Auth: &authorization{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }),
		Quota: permitFunc(func(context.Context, string, string, Role) error { return nil }), Sender: sendFunc(func(context.Context, Request) (Acknowledgement, error) {
			return Acknowledgement{}, nil
		})}
	for _, tt := range []struct {
		name            string
		lookup, refresh time.Duration
	}{
		{"zero lookup", 0, time.Second},
		{"zero refresh", time.Second, 0},
		{"negative lookup", -time.Second, time.Second},
	} {
		config := ports
		config.LookupTimeout, config.RefreshTimeout = tt.lookup, tt.refresh
		if service, err := New(config); err == nil || service != nil {
			t.Errorf("%s: New = %v, %v; want an error", tt.name, service, err)
		}
	}
	config := ports
	config.LookupTimeout, config.RefreshTimeout = time.Second, time.Second
	if _, err := New(config); err != nil {
		t.Fatal(err)
	}
}
