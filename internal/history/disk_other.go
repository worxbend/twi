//go:build !unix

package history

import (
	"errors"
)

func reserveDisk(string) error {
	return errors.New("history persistence requires supported Unix filesystem")
}
