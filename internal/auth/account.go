package auth

import "errors"

// ValidateAccountName accepts an explicit local credential-store name, never a
// path. Names are case-sensitive and do not imply a Twitch login or theme.
func ValidateAccountName(name string) error {
	if len(name) == 0 || len(name) > 64 {
		return errors.New("account name must contain 1 to 64 ASCII letters, digits, hyphens, or underscores")
	}
	for i, r := range name {
		alpha := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !alpha && (i == 0 || r != '_' && r != '-') {
			return errors.New("invalid account name")
		}
	}
	return nil
}
