package helix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

type chatAssetsCallCounts struct {
	globalEmotes  atomic.Int32
	channelEmotes atomic.Int32
	globalBadges  atomic.Int32
	channelBadges atomic.Int32
}

func newChatAssetsMetadataServer(t *testing.T) (*httptest.Server, *chatAssetsCallCounts) {
	t.Helper()
	counts := &chatAssetsCallCounts{}
	mux := http.NewServeMux()
	mux.HandleFunc("/emotes/global", func(w http.ResponseWriter, r *http.Request) {
		counts.globalEmotes.Add(1)
		if !checkChatAssetHeaders(t, r) {
			http.Error(w, "bad headers", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"25","name":"Kappa","images":{"url_1x":"https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/1.0","url_2x":"https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0","url_4x":"https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/3.0"},"format":["static"],"scale":["1.0","2.0","3.0"],"theme_mode":["light","dark"]}],"template":"https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}"}`)
	})
	mux.HandleFunc("/emotes/channel", func(w http.ResponseWriter, r *http.Request) {
		counts.channelEmotes.Add(1)
		if !checkChatAssetHeaders(t, r) || !checkBroadcasterID(t, r, "141981764") {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"304456832","name":"twitchdevPitchfork","images":{"url_2x":"https://static-cdn.jtvnw.net/emoticons/v2/304456832/static/light/2.0"},"format":["static"],"scale":["2.0"],"theme_mode":["light"]}],"template":"https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}"}`)
	})
	mux.HandleFunc("/badges/global", func(w http.ResponseWriter, r *http.Request) {
		counts.globalBadges.Add(1)
		if !checkChatAssetHeaders(t, r) {
			http.Error(w, "bad headers", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"set_id":"vip","versions":[{"id":"1","image_url_1x":"https://static-cdn.jtvnw.net/badges/v1/vip/1","image_url_2x":"https://static-cdn.jtvnw.net/badges/v1/vip/2","image_url_4x":"https://static-cdn.jtvnw.net/badges/v1/vip/3","title":"VIP","description":"VIP"}]}]}`)
	})
	mux.HandleFunc("/badges/channel", func(w http.ResponseWriter, r *http.Request) {
		counts.channelBadges.Add(1)
		if !checkChatAssetHeaders(t, r) || !checkBroadcasterID(t, r, "141981764") {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"set_id":"subscriber","versions":[{"id":"12","image_url_2x":"https://static-cdn.jtvnw.net/badges/v1/subscriber-12/2","title":"Subscriber"}]}]}`)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server, counts
}

func TestHelixChatAssetsClientGlobalAndChannelMetadata(t *testing.T) {
	server, counts := newChatAssetsMetadataServer(t)
	client := NewChatAssetsClient(ChatAssetsClientConfig{
		GlobalEmotesEndpoint:  server.URL + "/emotes/global",
		ChannelEmotesEndpoint: server.URL + "/emotes/channel",
		GlobalBadgesEndpoint:  server.URL + "/badges/global",
		ChannelBadgesEndpoint: server.URL + "/badges/channel",
		ClientConfig:          ClientConfig{ClientID: "client-id", OAuthToken: "oauth:access-token"},
	})

	global, err := client.GetGlobalEmotes(t.Context())
	if err != nil {
		t.Fatalf("GetGlobalEmotes error = %v", err)
	}
	if len(global) != 1 || global[0].ID != "25" || global[0].ImageURL() != "https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0" {
		t.Fatalf("global emotes = %#v, want Kappa templated URL", global)
	}
	channel, err := client.GetChannelEmotes(t.Context(), "141981764")
	if err != nil {
		t.Fatalf("GetChannelEmotes error = %v", err)
	}
	if len(channel) != 1 || channel[0].ID != "304456832" {
		t.Fatalf("channel emotes = %#v, want twitchdevPitchfork", channel)
	}
	badges, err := client.GetGlobalBadges(t.Context())
	if err != nil {
		t.Fatalf("GetGlobalBadges error = %v", err)
	}
	if len(badges) != 1 || badges[0].SetID != "vip" || badges[0].ImageURL() != "https://static-cdn.jtvnw.net/badges/v1/vip/2" {
		t.Fatalf("global badges = %#v, want vip medium URL", badges)
	}
	channelBadgesResult, err := client.GetChannelBadges(t.Context(), "141981764")
	if err != nil {
		t.Fatalf("GetChannelBadges error = %v", err)
	}
	if len(channelBadgesResult) != 1 || channelBadgesResult[0].SetID != "subscriber" || channelBadgesResult[0].ID != "12" {
		t.Fatalf("channel badges = %#v, want subscriber/12", channelBadgesResult)
	}
	for name, got := range map[string]int32{
		"global emotes":  counts.globalEmotes.Load(),
		"channel emotes": counts.channelEmotes.Load(),
		"global badges":  counts.globalBadges.Load(),
		"channel badges": counts.channelBadges.Load(),
	} {
		if got != 1 {
			t.Fatalf("%s calls = %d, want 1", name, got)
		}
	}
}

func TestHelixChatAssetsClientSkipsEmptyChannelLookup(t *testing.T) {
	client := NewChatAssetsClient(ChatAssetsClientConfig{
		ChannelEmotesEndpoint: "://bad-url",
		ChannelBadgesEndpoint: "://bad-url",
	})

	emotes, err := client.GetChannelEmotes(t.Context(), "")
	if err != nil {
		t.Fatalf("GetChannelEmotes error = %v", err)
	}
	badges, err := client.GetChannelBadges(t.Context(), " ")
	if err != nil {
		t.Fatalf("GetChannelBadges error = %v", err)
	}
	if len(emotes) != 0 || len(badges) != 0 {
		t.Fatalf("empty channel lookup returned emotes=%#v badges=%#v, want none", emotes, badges)
	}
}

func TestHelixChatAssetsClientMalformedMetadata(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/bad-json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[`)
	})
	mux.HandleFunc("/missing-fields", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"","name":"missing id","images":{"url_2x":"https://static-cdn.example/missing.png"}},{"id":"ok","name":"fallback","images":{}}],"template":""}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewChatAssetsClient(ChatAssetsClientConfig{
		GlobalEmotesEndpoint: server.URL + "/bad-json",
		GlobalBadgesEndpoint: server.URL + "/missing-fields",
	})
	if _, err := client.GetGlobalEmotes(t.Context()); err == nil {
		t.Fatal("GetGlobalEmotes error = nil, want malformed JSON error")
	}
	badges, err := client.GetGlobalBadges(t.Context())
	if err != nil {
		t.Fatalf("GetGlobalBadges error = %v", err)
	}
	if len(badges) != 0 {
		t.Fatalf("badges = %#v, want malformed badge metadata skipped", badges)
	}
}

func TestHelixChatAssetsClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, "bad token oauth:access-token Bearer bearer-secret")
	}))
	defer server.Close()

	client := NewChatAssetsClient(ChatAssetsClientConfig{
		GlobalEmotesEndpoint: server.URL,
		ClientConfig:         ClientConfig{OAuthToken: "oauth:access-token"},
	})
	_, err := client.GetGlobalEmotes(t.Context())
	if err == nil {
		t.Fatal("GetGlobalEmotes error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
	if !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("error = %q, want HTTP 401 detail", err.Error())
	}
}

func TestHelixChatAssetsClientHonorsContextCancellation(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-started
		cancel()
	}()

	client := NewChatAssetsClient(ChatAssetsClientConfig{GlobalEmotesEndpoint: server.URL})
	_, err := client.GetGlobalEmotes(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetGlobalEmotes error = %v, want context.Canceled", err)
	}
}

func TestEmoteMetadataImageURLPreference(t *testing.T) {
	metadata := twitch.EmoteMetadata{
		ID:          "25",
		TemplateURL: "https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}",
		Formats:     []string{"animated", "static"},
		Scales:      []string{"1.0", "2.0"},
		ThemeModes:  []string{"dark", "light"},
	}
	if got, want := metadata.ImageURL(), "https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0"; got != want {
		t.Fatalf("ImageURL = %q, want %q", got, want)
	}
	fallback := twitch.EmoteMetadata{ImageURL1X: "1x", ImageURL2X: "2x", ImageURL4X: "4x"}
	if got, want := fallback.ImageURL(), "2x"; got != want {
		t.Fatalf("fallback ImageURL = %q, want %q", got, want)
	}
}

func checkChatAssetHeaders(t *testing.T, r *http.Request) bool {
	t.Helper()
	ok := true
	if r.Method != http.MethodGet {
		t.Errorf("method = %s, want GET", r.Method)
		ok = false
	}
	if got := r.Header.Get("Client-Id"); got != "client-id" {
		t.Errorf("Client-Id = %q, want client-id", got)
		ok = false
	}
	if got := r.Header.Get("Authorization"); got != "Bearer access-token" {
		t.Errorf("Authorization = %q, want Bearer access-token", got)
		ok = false
	}
	return ok
}

func checkBroadcasterID(t *testing.T, r *http.Request, want string) bool {
	t.Helper()
	if got := r.URL.Query().Get("broadcaster_id"); got != want {
		t.Errorf("broadcaster_id = %q, want %s", got, want)
		return false
	}
	return true
}

func TestHelixChatAssetsClientDeduplicatesMetadataOptions(t *testing.T) {
	metadata := helixEmotesResponse{
		Template: "https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}",
		Data: []helixEmote{{
			ID:        "25",
			Images:    helixEmoteImages{URL2X: "https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0"},
			Formats:   []string{"static", "static"},
			Scales:    []string{"2.0", "2.0"},
			ThemeMode: []string{"light", "light"},
		}},
	}.emotes()

	if len(metadata) != 1 {
		t.Fatalf("metadata length = %d, want 1", len(metadata))
	}
	if !reflect.DeepEqual(metadata[0].Formats, []string{"static"}) {
		t.Fatalf("formats = %#v, want deduplicated static", metadata[0].Formats)
	}
}

func TestHelixChatAssetsClientSanitizesDisplayFields(t *testing.T) {
	emotes := helixEmotesResponse{
		Data: []helixEmote{{
			ID:     "25",
			Name:   "\x1b[31mKappa\u202e",
			Images: helixEmoteImages{URL2X: "https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0"},
		}},
	}.emotes()
	if len(emotes) != 1 || emotes[0].Name != "[31mKappa" {
		t.Fatalf("emotes = %#v, want sanitized name", emotes)
	}

	badges := helixBadgesResponse{
		Data: []helixBadgeSet{{
			SetID: "vip",
			Versions: []helixBadgeVersion{{
				ID:          "1",
				Title:       "\x1b]0;pwn\x07VIP",
				Description: "\x1b[2JVery Important\u202e",
				ImageURL2X:  "https://static-cdn.jtvnw.net/badges/v1/vip/2",
			}},
		}},
	}.badges()
	if len(badges) != 1 || badges[0].Title != "]0;pwnVIP" || badges[0].Description != "[2JVery Important" {
		t.Fatalf("badges = %#v, want sanitized title and description", badges)
	}
}
