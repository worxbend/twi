//go:build !unix

package doctor

import (
	"errors"
	"os"
)

// checkDirWritable falls back to a probe file where access(2) is not
// available. twi supports Unix only, so this keeps the package building on
// other platforms. The probe writes one temporary file inside dir, which
// already exists, and removes it; it never creates a directory.
func checkDirWritable(dir string) error {
	file, err := os.CreateTemp(dir, ".twi-doctor-write-test-*")
	if err != nil {
		return err
	}
	return errors.Join(file.Close(), os.Remove(file.Name()))
}
