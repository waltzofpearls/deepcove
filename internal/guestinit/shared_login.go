package guestinit

import "time"

// askDeadline is when one ask of the host for a shared login must end, at most limit from now. The asks
// before any agent starts also end together at firstPassEnds, so however many logins there are, they
// cannot hold the VM up past its boot limit. hasTime is false when that pass has no time left: the ask
// is not made, and the next round makes it. firstPassEnds is zero once that pass is over.
func askDeadline(now, firstPassEnds time.Time, limit time.Duration) (deadline time.Time, hasTime bool) {
	deadline = now.Add(limit)
	if firstPassEnds.IsZero() {
		return deadline, true
	}
	if !now.Before(firstPassEnds) {
		return time.Time{}, false
	}
	if firstPassEnds.Before(deadline) {
		deadline = firstPassEnds
	}
	return deadline, true
}
