//go:build windows

package sandbox

// Unconfined says how a process of kind k runs on Windows, where Flint has no
// sandbox: (true, nil) when the user allowed k (setting on and confirmed),
// else a *NotAllowedError. Stage (d) returns (false, nil) once Probe reports
// a working Windows sandbox; callers do not change.
func Unconfined(k Kind) (bool, error) { return decideUnconfined("windows", k, policyAllows(k)) }
