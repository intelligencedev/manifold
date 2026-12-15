//go:build desktoptest

package main

import "manifold/internal/desktoptest"

const instanceID = desktoptest.InstanceID

func prepareProfile() error { return desktoptest.Prepare() }
