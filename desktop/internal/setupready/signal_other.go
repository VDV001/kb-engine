//go:build !windows

package setupready

// Signal is a no-op outside Windows.
func Signal() {}
