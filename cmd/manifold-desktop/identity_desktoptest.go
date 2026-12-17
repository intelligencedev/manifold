//go:build desktoptest

package main

import "manifold/internal/desktoptest"

const instanceID = desktoptest.InstanceID

const appName = "Manifold"

func prepareProfile() error { return desktoptest.Prepare() }
