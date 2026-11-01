//go:build windows

package media

import "errors"

// diskFree is unavailable on Windows; uploads then rely on the byte budget
// alone instead of refusing on a free-space projection.
func diskFree(directory string) (int64, error) {
	return 0, errors.New("disk usage is not reported on this platform")
}
