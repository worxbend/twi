package auth

import "github.com/worxbend/twi/internal/secret"

// Forwarders to internal/secret while callers migrate (T-079). This file is
// deleted once no package refers to them.

// RedactedSecret forwards to secret.RedactedSecret.
const RedactedSecret = secret.RedactedSecret

type (
	// Secret forwards to secret.Secret.
	Secret = secret.Secret
	// Redactor forwards to secret.Redactor.
	Redactor = secret.Redactor
)

// NewSecret forwards to secret.NewSecret.
func NewSecret(value string) Secret {
	return secret.NewSecret(value)
}

// NewRedactor forwards to secret.NewRedactor.
func NewRedactor(secrets ...Secret) Redactor {
	return secret.NewRedactor(secrets...)
}
