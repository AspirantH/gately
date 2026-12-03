//go:build !windows

package storage

import (
	"context"
	"errors"

	"github.com/wangwanjie/gately/internal/binstall"
)

func winFspStatus() (binstall.Installed, error) { return binstall.Installed{}, nil }

func winFspCheck() error { return errors.New("WinFsp 仅适用于 Windows") }

func installWinFsp(context.Context, string, string, string) error {
	return errors.New("WinFsp 仅适用于 Windows")
}

func uninstallWinFsp() error { return errors.New("WinFsp 仅适用于 Windows") }
