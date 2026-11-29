//go:build !unix

package sqlite

import (
	"errors"
)

func reserveDisk(string) error {
	return errors.New("history persistence requires supported Unix filesystem")
}
