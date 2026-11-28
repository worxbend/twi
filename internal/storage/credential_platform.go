package storage

import (
	"fmt"
	"strings"
)

type credentialFilePlatform struct {
	Supported bool
	Reason    string
	Action    string
}

func (p credentialFilePlatform) validate() error {
	if p.Supported {
		return nil
	}
	reason := strings.TrimSpace(p.Reason)
	if reason == "" {
		reason = "credential-file fallback is disabled on this platform"
	}
	action := strings.TrimSpace(p.Action)
	if action != "" {
		reason += "; " + action
	}
	return fmt.Errorf("%w: %s", ErrUnsupportedCredentialFilePlatform, reason)
}
