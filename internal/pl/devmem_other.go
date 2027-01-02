//go:build !(linux && arm)

package pl

// OpenDevMem is unavailable outside linux/arm; callers get ErrUnsupported and
// continue with pl_ready=0.
func OpenDevMem(path string, base uint64) (Device, error) {
	return nil, ErrUnsupported
}
