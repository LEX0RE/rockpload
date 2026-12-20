//go:build !windows

package app

func applyUpdateElevated(_ []byte, cause error) error {
	return cause
}

func RunUpdateHelper(_ []string) (bool, int) {
	return false, 0
}
