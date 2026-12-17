//go:build !desktoptest && !sidebyside

package main

// instanceID names the process that Wails forwards later launches to.
const instanceID = "com.intelligence.manifold.desktop"

// appName titles the window and the menu bar item.
const appName = "Manifold"

// prepareProfile is the hook where the desktoptest build selects its fixture.
// A release build always uses the profile of the current user.
func prepareProfile() error { return nil }
