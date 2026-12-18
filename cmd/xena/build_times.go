package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/tahardi/xena/internal/vm"
)

func writeBuildTimes(w io.Writer, total time.Duration, phases []vm.Phase) error {
	var out strings.Builder
	fmt.Fprintf(&out, "vm ready in %s\n", total.Round(time.Second))

	for _, phase := range phases {
		fmt.Fprintf(&out, "  %-15s %s\n", phase.Name, phase.Took.Round(time.Second))
	}

	if _, err := io.WriteString(w, out.String()); err != nil {
		return fmt.Errorf("printing build times: %w", err)
	}

	return nil
}
