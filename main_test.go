package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestWrapWithPresenterKeepsPartialOutputAndError(t *testing.T) {
	const failure = "the real failure"

	build := func(printError bool) *cobra.Command {
		c := &cobra.Command{Use: "x", SilenceErrors: true, SilenceUsage: true}
		c.RunE = func(cmd *cobra.Command, args []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), "note: partial output")
			if printError {
				fmt.Fprintln(cmd.ErrOrStderr(), failure)
			}
			return errors.New(failure)
		}
		return c
	}

	t.Run("partial output is kept and the error appended", func(t *testing.T) {
		var out, errOut bytes.Buffer
		c := build(false)
		WrapWithPresenter(c, &out, &errOut)
		_ = c.Execute()

		got := errOut.String()
		if !strings.Contains(got, "note: partial output") {
			t.Fatalf("partial output lost:\n%s", got)
		}
		if !strings.Contains(got, failure) {
			t.Fatalf("error lost:\n%s", got)
		}
	})

	t.Run("error already printed is not duplicated", func(t *testing.T) {
		var out, errOut bytes.Buffer
		c := build(true)
		WrapWithPresenter(c, &out, &errOut)
		_ = c.Execute()

		if n := strings.Count(errOut.String(), failure); n != 1 {
			t.Fatalf("error printed %d times:\n%s", n, errOut.String())
		}
	})
}
