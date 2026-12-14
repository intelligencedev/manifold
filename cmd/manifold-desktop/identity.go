//go:build !desktoptest

package main

// instanceID names the process that Wails forwards later launches to.
const instanceID = "com.intelligence.manifold.desktop"

// prepareProfile is the hook where the desktoptest build selects its fixture.
// A release build always uses the profile of the current user.
func prepareProfile() error { return nil }

// The native suite rehearses the P01 cutover without a published token.
const legacyDiscovery = true
