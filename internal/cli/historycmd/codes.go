package historycmd

import "github.com/worxbend/twi/internal/cli/parse"

// exitCode aliases the process statuses defined in parse.
type exitCode = parse.Code

const (
	exitOK      = parse.OK
	exitUsage   = parse.Usage
	exitLocalIO = parse.LocalIO
)
