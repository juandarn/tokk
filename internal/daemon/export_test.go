package daemon

import "time"

// SetNavTimeout lets tests shorten the navigation deadline.
func (br *Browser) SetNavTimeout(d time.Duration) { br.navTimeout = d }
