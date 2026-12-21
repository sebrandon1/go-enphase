package cmd

import "strconv"

// Process exit codes.
const (
	// ExitOpenAlerts is returned by `alerts` when anything is open, so scripts
	// and cron can tell "problems" (2) apart from "the tool failed" (1).
	ExitOpenAlerts = 2
)

// ExitError carries a specific process exit code through Execute. Err, when
// set, is printed to stderr by main; a nil Err exits silently.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return "exit status " + strconv.Itoa(e.Code)
}

func (e *ExitError) Unwrap() error { return e.Err }
