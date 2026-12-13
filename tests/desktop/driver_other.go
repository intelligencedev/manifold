//go:build !darwin && !windows

package desktop

import (
	"errors"
	"runtime"
)

var errUnsupported = errors.New("no native desktop driver for " + runtime.GOOS)

type unsupported struct{}

func newDriver() driver { return unsupported{} }

func (unsupported) ready() error                            { return errUnsupported }
func (unsupported) elements(int) ([]Element, error)         { return nil, errUnsupported }
func (unsupported) press(int, string, string) error         { return errUnsupported }
func (unsupported) write(int, string, string, string) error { return errUnsupported }
func (unsupported) quit(int) error                          { return errUnsupported }
func (unsupported) screenshot(int, string) error            { return errUnsupported }
