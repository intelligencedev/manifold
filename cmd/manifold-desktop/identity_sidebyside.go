//go:build sidebyside && !desktoptest

package main

// instanceID names the process that Wails forwards later launches to. The
// side-by-side edition has its own, so launching it never activates an
// installed Manifold, and launching that never activates this one.
const instanceID = "com.intelligence.manifold.refactor"

// appName titles the window and the menu bar item, so the two apps are easy
// to tell apart.
const appName = "Manifold Refactor"

// prepareProfile has nothing to select: the edition's profile folder is
// already its own (see profile.DirectoryName).
func prepareProfile() error { return nil }
