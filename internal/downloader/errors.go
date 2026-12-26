package downloader

import (
	"errors"
	"fmt"

	"github.com/Nomadcxx/yorkie/internal/httpx"
)

// ErrRejected means the downloader definitively rejected the submission.
var ErrRejected = errors.New("nothing was sent")

// ErrStillActive refuses to send a job the downloader is still working on.
var ErrStillActive = errors.New("this download is still in the downloader")

// SendFailure classifies a failed upload to the named downloader. A request
// that never connected, or that got a 4xx, is ErrRejected; anything else
// leaves the outcome unknown.
func SendFailure(name string, err error) error {
	switch {
	case errors.Is(err, httpx.ErrNotSent):
		return fmt.Errorf("%s could not be reached; %w", name, ErrRejected)
	case errors.Is(err, httpx.ErrUnauthorized), errors.Is(err, httpx.ErrBlocked):
		return fmt.Errorf("%s refused the login; check it in Settings; %w", name, ErrRejected)
	case httpx.Definite(err):
		return fmt.Errorf("%s refused the request; %w", name, ErrRejected)
	}
	return err
}
