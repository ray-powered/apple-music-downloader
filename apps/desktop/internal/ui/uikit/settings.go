package uikit

import (
	"time"
)

// StatusDelay is how long a request runs before the screen says it is under
// way: one that answers sooner shows its answer alone, with no flash of the
// waiting state.
const StatusDelay = 250 * time.Millisecond
