package account

import "github.com/worxbend/twi/internal/cli/parse"

// exitCode aliases the process statuses defined in parse.
type exitCode = parse.Code

const (
	exitOK          = parse.OK
	exitInternal    = parse.Internal
	exitUsage       = parse.Usage
	exitUnavailable = parse.Unavailable
	exitLocalIO     = parse.LocalIO
)

// storeUnavailable is the detail when no credential store can serve the process.
const storeUnavailable = "credential store unavailable"
