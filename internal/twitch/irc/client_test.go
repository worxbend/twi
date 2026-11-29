package irc

import "github.com/worxbend/twi/internal/chatservice"

// chatservice runs Client as its Reader. ADR 0011 forbids production irc code
// from importing chatservice, so the compile-time check lives in a test file:
// go vet and go test fail if Client stops satisfying the interface.
var _ chatservice.Reader = (*Client)(nil)
