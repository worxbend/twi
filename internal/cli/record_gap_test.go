package cli

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// gapScriptReader plays one scripted connection: alpha joins, Twitch asks for
// a reconnect, alpha rejoins, the reader drops two events, then the transport
// disconnects. The service checks the drop counter as soon as it receives an
// event, so an unselected fence message makes sure the rejoin was handled
// before the drop: an overflow gap is recorded only for a ready channel.
type gapScriptReader struct{ dropped atomic.Uint64 }

func (r *gapScriptReader) Close() error          { return nil }
func (r *gapScriptReader) DroppedEvents() uint64 { return r.dropped.Load() }
func (r *gapScriptReader) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	events := make(chan twitch.Event)
	go func() {
		defer close(events)
		joined := twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
		script := []twitch.Event{
			joined,
			{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventReconnect}},
			joined,
			{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "fence", Channel: "zeta", AuthorLogin: "viewer", Text: "unselected"}},
			{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect}},
		}
		for i, e := range script {
			if i == len(script)-1 {
				r.dropped.Store(2)
			}
			select {
			case events <- e:
			case <-ctx.Done():
				return
			}
		}
		<-ctx.Done()
	}()
	return events, nil
}

// joinOnlyReader joins alpha and then idles until closed.
type joinOnlyReader struct{}

func (joinOnlyReader) Close() error { return nil }
func (joinOnlyReader) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	events := make(chan twitch.Event, 1)
	events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
	go func() { <-ctx.Done(); close(events) }()
	return events, nil
}

type recordGapCase struct {
	name       string
	config     func() chatservice.Config
	wantCode   exitCode
	wantCauses []string
}

var recordGapCases = []recordGapCase{
	{
		name: "transport gaps",
		config: func() chatservice.Config {
			dials := 0
			return chatservice.Config{MaxReconnects: 1, Factory: func(context.Context) (chatservice.Reader, error) {
				dials++
				if dials > 1 {
					return nil, errors.New("dial refused")
				}
				return &gapScriptReader{}, nil
			}}
		},
		wantCode:   4,
		wantCauses: []string{"reconnecting", "upstream_overflow", "disconnected"},
	},
	{
		name: "authorization gap",
		config: func() chatservice.Config {
			var checks atomic.Int32
			return chatservice.Config{
				ValidationInterval: 20 * time.Millisecond,
				Validate: func(context.Context) error {
					if checks.Add(1) > 1 {
						return twitch.ErrAuthFailed
					}
					return nil
				},
				Factory: func(context.Context) (chatservice.Reader, error) { return joinOnlyReader{}, nil },
			}
		},
		wantCode:   3,
		wantCauses: []string{"authorization_failed"},
	},
}

// TestRecordPersistsGapReasonsVerbatim pins the gap cause strings record
// writes to history and prints in JSONL diagnostics. Both are persisted or
// published contracts, so the wire values must never change.
func TestRecordPersistsGapReasonsVerbatim(t *testing.T) {
	t.Parallel()
	for _, tt := range recordGapCases {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "private", "history.db")
			r := newTestRunner(t)
			r.dataReader = func(context.Context, dataOptions, automation.Transport) (*chatservice.Service, error) {
				cfg := tt.config()
				cfg.Channels = twitchtest.MustChannels("alpha")
				return chatservice.New(cfg)
			}
			var stdout, stderr bytes.Buffer

			code := r.runRecord(context.Background(), []string{"--channel", "alpha", "--history", path, "--diagnostic-format", "jsonl"}, &stdout, &stderr)

			if code != tt.wantCode {
				t.Fatalf("code = %d, want %d (stderr %q)", code, tt.wantCode, stderr.String())
			}
			if got := storedGapCauses(t, path); !slices.Equal(got, sortedCopy(tt.wantCauses)) {
				t.Fatalf("stored gap causes = %v, want %v", got, tt.wantCauses)
			}
			for _, cause := range tt.wantCauses {
				line := `{"schema_version":1,"type":"diagnostic","code":"capture_gap","message":"` + cause + `"}`
				if !strings.Contains(stderr.String(), line) {
					t.Fatalf("stderr = %q, want line %s", stderr.String(), line)
				}
			}
		})
	}
}

func storedGapCauses(t *testing.T, path string) []string {
	t.Helper()
	store, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	status, err := store.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	causes := make([]string, 0, len(status.Gaps))
	for _, gap := range status.Gaps {
		causes = append(causes, gap.Cause)
	}
	slices.Sort(causes)
	return causes
}

func sortedCopy(values []string) []string {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	return sorted
}
