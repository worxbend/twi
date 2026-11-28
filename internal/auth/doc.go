// Package auth contains OAuth login, token and scope primitives.
//
// Credential values are held as secret.Secret, so ordinary formatting and JSON
// encoding redact them. Callers must use explicit reveal paths only at the
// boundary that sends credentials to Twitch or writes them through the storage
// layer.
package auth
