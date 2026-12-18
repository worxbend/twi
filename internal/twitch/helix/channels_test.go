package helix

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
)

func TestHelixChannelsClientGetChannelInformation(t *testing.T) {
	server := helixServer(t, wantRequest{
		method: http.MethodGet,
		header: authHeaders,
		query:  url.Values{"broadcaster_id": {"123"}},
	}, reply(http.StatusOK, `{"data":[{"broadcaster_id":"123","broadcaster_login":"alpha","broadcaster_name":"Alpha","game_id":"509658","game_name":"Just Chatting","title":"Hello","broadcaster_language":"en","tags":["English","Chill"]}]}`))

	client := NewChannelsClient(ClientConfig{
		Endpoint:   server.URL,
		ClientID:   "client-id",
		OAuthToken: "oauth:access-token",
	})

	info, err := client.GetChannelInformation(t.Context(), "123")
	if err != nil {
		t.Fatalf("GetChannelInformation error = %v", err)
	}
	want := broadcast.ChannelInfo{
		BroadcasterID:    "123",
		BroadcasterLogin: "alpha",
		BroadcasterName:  "Alpha",
		GameID:           "509658",
		GameName:         "Just Chatting",
		Title:            "Hello",
		Language:         "en",
		Tags:             []string{"English", "Chill"},
	}
	if !reflect.DeepEqual(info, want) {
		t.Fatalf("info = %#v, want %#v", info, want)
	}
}

func TestHelixChannelsClientGetChannelInformationMissingBroadcasterID(t *testing.T) {
	client := NewChannelsClient(ClientConfig{Endpoint: "http://unused.invalid"})
	_, err := client.GetChannelInformation(t.Context(), "  ")
	if err == nil {
		t.Fatal("GetChannelInformation error = nil, want missing broadcaster ID error")
	}
}

func TestHelixChannelsClientModifyChannelInformationSendsOnlySetFields(t *testing.T) {
	var gotBody map[string]any
	server := helixServer(t, wantRequest{
		method: http.MethodPatch,
		query:  url.Values{"broadcaster_id": {"123"}},
	}, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	client := NewChannelsClient(ClientConfig{
		Endpoint:   server.URL,
		ClientID:   "client-id",
		OAuthToken: "oauth:access-token",
	})

	err := client.ModifyChannelInformation(t.Context(), "123", broadcast.ChannelInfoUpdate{Title: new("New title")})
	if err != nil {
		t.Fatalf("ModifyChannelInformation error = %v", err)
	}
	want := map[string]any{"title": "New title"}
	if !reflect.DeepEqual(gotBody, want) {
		t.Fatalf("body = %#v, want %#v", gotBody, want)
	}
}

func TestHelixChannelsClientModifyChannelInformationEmptyUpdateSkipsNetwork(t *testing.T) {
	client := NewChannelsClient(ClientConfig{Endpoint: "http://unused.invalid"})
	if err := client.ModifyChannelInformation(t.Context(), "123", broadcast.ChannelInfoUpdate{}); err != nil {
		t.Fatalf("ModifyChannelInformation error = %v, want nil for empty update", err)
	}
}

func TestHelixChannelsClientMissingScopeIsDetectable(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusUnauthorized, `{"error":"Unauthorized","status":401,"message":"Missing scope: user:edit:broadcast or channel:manage:broadcast or channel_editor"}`))

	client := NewChannelsClient(ClientConfig{Endpoint: server.URL, OAuthToken: "oauth:access-token"})
	_, err := client.GetChannelInformation(t.Context(), "123")
	if err == nil {
		t.Fatal("GetChannelInformation error = nil, want 401 error")
	}
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true for a 401 response", err)
	}

	modifyErr := client.ModifyChannelInformation(t.Context(), "123", broadcast.ChannelInfoUpdate{Title: new("x")})
	if !broadcast.IsMissingScope(modifyErr) {
		t.Fatalf("IsMissingScope(%v) = false, want true for a 401 response", modifyErr)
	}
}

func TestIsMissingScopeFalseForOtherErrors(t *testing.T) {
	if broadcast.IsMissingScope(nil) {
		t.Fatal("IsMissingScope(nil) = true, want false")
	}
	if broadcast.IsMissingScope(fmt.Errorf("some other error")) {
		t.Fatal("IsMissingScope(generic error) = true, want false")
	}
}

func TestHelixChannelsClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusForbidden, "server saw oauth:access-token and Bearer bearer-secret"))

	client := NewChannelsClient(ClientConfig{
		Endpoint:   server.URL,
		OAuthToken: "oauth:access-token",
	})
	_, err := client.GetChannelInformation(t.Context(), "123")
	if err == nil {
		t.Fatal("GetChannelInformation error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
}

func TestHelixChannelsClientSanitizesDisplayFields(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusOK, `{"data":[{"broadcaster_id":"123","broadcaster_login":"\u001b[31malpha\u202e","broadcaster_name":"\u001b]0;x\u0007Alpha","game_id":"509658","game_name":"Just\u202eChatting","title":"Hi\u001b[2J","broadcaster_language":"\u001b]0;lang\u0007en\u202e","tags":["\u001b[31mEng"]}]}`))

	client := NewChannelsClient(ClientConfig{Endpoint: server.URL})
	info, err := client.GetChannelInformation(t.Context(), "123")
	if err != nil {
		t.Fatalf("GetChannelInformation error = %v", err)
	}
	want := broadcast.ChannelInfo{
		BroadcasterID:    "123",
		BroadcasterLogin: "[31malpha",
		BroadcasterName:  "]0;xAlpha",
		GameID:           "509658",
		GameName:         "JustChatting",
		Title:            "Hi[2J",
		Language:         "]0;langen",
		Tags:             []string{"[31mEng"},
	}
	if !reflect.DeepEqual(info, want) {
		t.Fatalf("info = %#v, want %#v", info, want)
	}
	for _, field := range []string{info.BroadcasterLogin, info.BroadcasterName, info.GameName, info.Title, info.Language, info.Tags[0]} {
		if textsafe.NeedsSanitizing(field) {
			t.Fatalf("field %q is not display-safe", field)
		}
	}
}
