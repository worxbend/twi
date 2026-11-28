package cli

import (
	"fmt"
	"io"

	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/textsafe"
)

// printDoctorCheck is the last stop before the terminal for every doctor
// line, including checks built outside doctor.Run, so it strips terminal
// controls from the text a check may quote from a store or a remote error.
// Redaction already happened where each check was built.
func printDoctorCheck(stdout io.Writer, check doctor.Check) {
	fmt.Fprintf(stdout, "[%s] %s: %s\n", check.Status, textsafe.Display(check.Name), textsafe.Display(check.Detail))
}
