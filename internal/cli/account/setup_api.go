package account

import (
	"bufio"
	"io"
)

// NewWizard reads prompts from reader and writes them to stdout.
func NewWizard(reader *bufio.Reader, stdout io.Writer) Wizard {
	return Wizard{reader: reader, stdout: stdout}
}

// Channels are the default channels selected by the setup flags.
func (o setupFlagOptions) Channels() []string { return o.channels }
