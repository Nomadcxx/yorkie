package artifact

import "errors"

// ErrResolutionUncertain marks an artifact resolution that may have changed
// the source account before losing its response.
var ErrResolutionUncertain = errors.New("source action may have taken effect")

// ErrNotIndexed means the release is unlocked but no NZB indexer lists it yet.
// Retrying later is safe.
var ErrNotIndexed = errors.New("the NZB is not indexed yet. Try again later")
