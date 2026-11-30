//go:build !linux

package view

import (
	"errors"
	"os"
)

// Live reads pin every component by descriptor, which this build supports on Linux only.
func openPinned(string, string, bool, bool) (*os.File, error) {
	return nil, errors.New("live reads need Linux")
}

func openPinnedAt(*os.File, string, string, bool, bool) (*os.File, error) {
	return nil, errors.New("live reads need Linux")
}
