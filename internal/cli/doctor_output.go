package cli

import (
	"fmt"
	"io"

	"github.com/worxbend/twi/internal/doctor"
)

func printDoctorCheck(stdout io.Writer, check doctor.Check) {
	fmt.Fprintf(stdout, "[%s] %s: %s\n", check.Status, check.Name, check.Detail)
}
