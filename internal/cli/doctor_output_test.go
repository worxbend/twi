package cli

import (
	"bytes"
	"testing"

	"github.com/worxbend/twi/internal/doctor"
)

// TestPrintDoctorCheckStripsTerminalControls pins T-183: doctor details can
// quote remote or store error text, and the printer is the last point before
// the terminal.
func TestPrintDoctorCheckStripsTerminalControls(t *testing.T) {
	t.Parallel()
	var stdout bytes.Buffer

	printDoctorCheck(&stdout, doctor.Check{
		Name:   "credential store",
		Status: doctor.StatusWarn,
		Detail: "keyring load failed: \x1b]0;pwned\x07denied",
	})

	if got, want := stdout.String(), "[warn] credential store: keyring load failed: ]0;pwneddenied\n"; got != want {
		t.Fatalf("printDoctorCheck = %q, want %q", got, want)
	}
}
