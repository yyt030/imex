package common

import (
	"fmt"

	"github.com/pkg/errors"
)

// UsageError marks an error as a command-line / parameter problem rather than a
// runtime failure. main.go maps it to exit code 2 (matching DB2's "bad usage"
// code), while any other error exits 1.
type UsageError struct {
	msg string
}

func (e *UsageError) Error() string { return e.msg }

// Usagef builds a UsageError with the usual printf formatting. Validation
// helpers in cmd/ use it so that every rejected option produces the same exit
// code and the same "invalid --option ..." phrasing, and so the message names
// the exact long option the user must fix.
func Usagef(format string, args ...interface{}) error {
	return &UsageError{msg: fmt.Sprintf(format, args...)}
}

// IsUsageError reports whether err (possibly wrapped) is a UsageError.
func IsUsageError(err error) bool {
	var ue *UsageError
	return errors.As(err, &ue)
}

// DifferencesError is the non-fatal signal from `compare --fail-on-diff`: the
// report was produced normally, but at least one real structural diff was
// found and the caller asked for a nonzero exit so CI can gate on it. It is not
// a runtime failure, so Execute() does not log it as "command failed"; main.go
// maps it to exit code 3, distinct from 1 (runtime error) and 2 (usage error).
// Word-level spelling differences never carry this signal.
type DifferencesError struct {
	Diff int
}

func (e *DifferencesError) Error() string {
	return fmt.Sprintf("tables differ (%d diff)", e.Diff)
}

// IsDifferencesError reports whether err (possibly wrapped) is a
// DifferencesError.
func IsDifferencesError(err error) bool {
	var de *DifferencesError
	return errors.As(err, &de)
}
