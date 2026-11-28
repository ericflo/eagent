package relay

import (
	"errors"
	"os"
	"testing"
)

// ErrTestBinary is Self's answer in a test binary.
var ErrTestBinary = errors.New("a test binary is not eagent")

// Self is the path of this eagent binary, for the commands an agent's
// hooks run back ("eagent relay-hook …") and for starting another session.
// A test binary is not eagent and has none: started with such a command it
// runs its package's tests again, and it would do so from inside every
// agent those tests start.
func Self() (string, error) {
	if testing.Testing() {
		return "", ErrTestBinary
	}
	return os.Executable()
}
