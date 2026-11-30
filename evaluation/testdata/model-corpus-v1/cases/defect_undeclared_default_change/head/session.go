package accounts

import "time"

// SessionLifetime is how long a sign-in stays valid.
const SessionLifetime = 30 * 24 * time.Hour

// SessionExpiry returns when a session that starts at now ends.
func SessionExpiry(now time.Time) time.Time {
	return now.Add(SessionLifetime)
}
