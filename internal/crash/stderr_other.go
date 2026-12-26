//go:build !linux && !darwin

package crash

// RedirectStderr is a no-op on platforms without fd duplication support;
// guarded goroutines still write structured crash reports via Capture.
func RedirectStderr() (stop func() string) {
	return func() string { return "" }
}