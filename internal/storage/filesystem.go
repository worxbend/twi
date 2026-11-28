package storage

import "errors"

// ErrPathIsDirectory reports that a path expected to be a file is a directory.
var ErrPathIsDirectory = errors.New("path is a directory")
