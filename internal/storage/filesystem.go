package storage

import (
	"errors"
	"os"
)

// ErrPathIsDirectory reports that a path expected to be a file is a directory.
var ErrPathIsDirectory = errors.New("path is a directory")

// CheckReadableFile verifies that path names an existing readable file.
func CheckReadableFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return ErrPathIsDirectory
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return file.Close()
}
