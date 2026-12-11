//go:build !windows

package api

import (
	"context"
	"errors"
)

func pickFolderNative(_ context.Context, _, _ string) (string, bool, error) {
	return "", false, errors.New("native folder picker is only supported on Windows")
}
