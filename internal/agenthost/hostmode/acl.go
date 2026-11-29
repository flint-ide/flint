package hostmode

import "fmt"

// aceInfo is one entry of an access control list, as far as Flint cares.
type aceInfo struct {
	SID   string
	Allow bool
}

// Well-known SIDs a run directory may mention besides the user's.
const (
	sidSystem         = "S-1-5-18"
	sidAdministrators = "S-1-5-32-544"
)

// checkDescriptor decides whether a file's or directory's owner and access
// control list keep it private to user: owned by the user (or by the
// Administrators group, the owner of what an elevated process creates, or
// SYSTEM); every entry an allow entry for the user or SYSTEM, so no one else
// can open it; and, for the run directory itself, a protected list, so
// nothing is inherited from above. A file inside inherits its directory's
// entries and is not itself protected.
func checkDescriptor(owner string, protected bool, aces []aceInfo, user string, needProtected bool) error {
	switch owner {
	case user, sidAdministrators, sidSystem:
	default:
		return fmt.Errorf("it belongs to %s, not to us", owner)
	}
	if needProtected && !protected {
		return fmt.Errorf("its access list inherits entries from the folder above")
	}
	for _, a := range aces {
		if !a.Allow || (a.SID != user && a.SID != sidSystem) {
			return fmt.Errorf("it is accessible to %s", a.SID)
		}
	}
	if len(aces) == 0 {
		return fmt.Errorf("its access list is empty or missing")
	}
	return nil
}
