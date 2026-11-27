package downloader

import "errors"

// ErrRejected means the downloader definitively rejected the submission.
var ErrRejected = errors.New("download submission rejected")
