package automation

// Authorization names the token a message was sent with. The values are wire
// strings: send results publish them as "authorization", so they must never
// change.
type Authorization string

const (
	// AuthorizationUser is the user's own OAuth token.
	AuthorizationUser Authorization = "user"
	// AuthorizationApp is an app access token sending as an explicit sender.
	AuthorizationApp Authorization = "app"
)
