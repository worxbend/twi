package doctor

import (
	"errors"
	"os"
)

// errPathIsDirectory reports that a path expected to be a file is a directory.
var errPathIsDirectory = errors.New("path is a directory")

// checkReadableFile verifies that path names an existing readable file.
func checkReadableFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errPathIsDirectory
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return file.Close()
}
