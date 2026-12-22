//go:build !darwin && !windows

package update

import (
	"context"
	"errors"
)

// Elsewhere onon comes from a package, which its package manager upgrades,
// or is downloaded again.

type staging struct{}

var errNotInstallable = errors.New("onon does not update itself on this system")

func installable() error                                     { return errNotInstallable }
func assetName(string) string                                { return "" }
func stage(context.Context, string, string) (staging, error) { return staging{}, errNotInstallable }
func (staging) Install(context.Context) error                { return errNotInstallable }
func (staging) Discard()                                     {}
