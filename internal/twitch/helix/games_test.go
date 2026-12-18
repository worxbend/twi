package helix

import (
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
)

func TestHelixGamesClientSearchCategories(t *testing.T) {
	server := helixServer(t, wantRequest{query: url.Values{"query": {"fort"}, "first": {"20"}}},
		reply(http.StatusOK, `{"data":[{"id":"33214","name":"Fortnite"},{"id":"509670","name":"Fortnite Creative"}]}`))

	client := NewGamesClient(ClientConfig{Endpoint: server.URL})
	games, err := client.SearchCategories(t.Context(), "fort", 0)
	if err != nil {
		t.Fatalf("SearchCategories error = %v", err)
	}
	want := []broadcast.Game{{ID: "33214", Name: "Fortnite"}, {ID: "509670", Name: "Fortnite Creative"}}
	if !reflect.DeepEqual(games, want) {
		t.Fatalf("games = %#v, want %#v", games, want)
	}
}

func TestHelixGamesClientSearchCategoriesClampsLimit(t *testing.T) {
	server := helixServer(t, wantRequest{query: url.Values{"first": {"100"}}}, reply(http.StatusOK, `{"data":[]}`))

	client := NewGamesClient(ClientConfig{Endpoint: server.URL})
	if _, err := client.SearchCategories(t.Context(), "x", 500); err != nil {
		t.Fatalf("SearchCategories error = %v", err)
	}
}

func TestHelixGamesClientSearchCategoriesNoMatches(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusOK, `{"data":[]}`))

	client := NewGamesClient(ClientConfig{Endpoint: server.URL})
	games, err := client.SearchCategories(t.Context(), "zzzznonexistent", 20)
	if err != nil {
		t.Fatalf("SearchCategories error = %v", err)
	}
	if len(games) != 0 {
		t.Fatalf("games = %#v, want empty", games)
	}
}

func TestHelixGamesClientEmptyQuerySkipsNetwork(t *testing.T) {
	client := NewGamesClient(ClientConfig{Endpoint: "http://unused.invalid"})
	games, err := client.SearchCategories(t.Context(), "   ", 20)
	if err != nil || games != nil {
		t.Fatalf("SearchCategories(empty) = (%#v, %v), want (nil, nil)", games, err)
	}
}

func TestHelixGamesClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusForbidden, "server saw oauth:access-token and Bearer bearer-secret"))

	client := NewGamesClient(ClientConfig{
		Endpoint:   server.URL,
		OAuthToken: "oauth:access-token",
	})
	_, err := client.SearchCategories(t.Context(), "Some Game", 20)
	if err == nil {
		t.Fatal("SearchCategories error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
}
