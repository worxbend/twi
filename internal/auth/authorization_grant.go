package auth

// AuthorizationGrant reports whether a user has authorized this application
// and with which scopes. App-token sending checks the sender's and the
// broadcaster's grants before every send.
type AuthorizationGrant struct {
	UserID     string
	Scopes     []Scope
	Authorized bool
}
