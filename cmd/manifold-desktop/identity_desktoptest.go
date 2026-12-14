//go:build desktoptest

package main

import "manifold/internal/desktoptest"

const instanceID = desktoptest.InstanceID

func prepareProfile() error { return desktoptest.Prepare() }

// The native suite rehearses the P01 cutover without a published token.
const legacyDiscovery = false
