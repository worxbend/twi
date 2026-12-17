package helix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/twitch"
)

type authorizationGrantWire struct {
	UserID     string       `json:"user_id"`
	Scopes     []auth.Scope `json:"scopes"`
	Authorized bool         `json:"has_authorized"`
}
type AuthorizationClient struct {
	transport
	endpoint string
}

func NewAuthorizationClient(config ClientConfig) *AuthorizationClient {
	return &AuthorizationClient{transport: newTransport(config), endpoint: endpointOrDefault(config.Endpoint, defaultHelixAuthorizationURL)}
}
func (c *AuthorizationClient) GetGrants(ctx context.Context, ids []string) ([]auth.AuthorizationGrant, error) {
	if len(ids) < 1 || len(ids) > 10 {
		return nil, errors.New("authorization lookup requires 1 to 10 user IDs")
	}
	parsed, err := url.Parse(c.endpoint)
	if err != nil {
		return nil, errors.New("invalid authorization endpoint")
	}
	query := parsed.Query()
	wanted := map[string]bool{}
	for _, id := range ids {
		if id == "" {
			return nil, errors.New("authorization lookup requires user IDs")
		}
		query.Add("user_id", id)
		wanted[id] = true
	}
	parsed.RawQuery = query.Encode()
	result, err := getJSON[struct {
		Data []authorizationGrantWire `json:"data"`
	}](ctx, c.transport, parsed.String(), errorLabels{action: "get Twitch application grants", subject: "application grants", endpoint: "Get Authorization By User"})
	if err != nil {
		if httpErr, ok := errors.AsType[*HTTPError](err); ok && (httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden) {
			return nil, fmt.Errorf("%w: %w", err, twitch.ErrAuthFailed)
		}
		return nil, err
	}
	grants := make([]auth.AuthorizationGrant, 0, len(result.Data))
	seen := map[string]bool{}
	for _, grant := range result.Data {
		if !wanted[grant.UserID] || seen[grant.UserID] {
			return nil, errors.New("invalid application grant identities")
		}
		seen[grant.UserID] = true
		grants = append(grants, auth.AuthorizationGrant{UserID: grant.UserID, Scopes: grant.Scopes, Authorized: grant.Authorized})
	}
	if len(seen) != len(wanted) {
		return nil, errors.New("application grant response incomplete")
	}
	return grants, nil
}
