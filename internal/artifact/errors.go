package artifact

import "errors"

// ErrResolutionUncertain marks an artifact resolution that may have changed
// the source account before losing its response.
var ErrResolutionUncertain = errors.New("source action may have taken effect")
