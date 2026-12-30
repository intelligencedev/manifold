package desktop

// DisableNativeTextCorrections turns off OS- and WebView-level autocorrect,
// spell checking, grammar checking, smart quotes/dashes, and text replacement
// for the desktop application before the webview initializes.
func DisableNativeTextCorrections() {
	disableNativeTextCorrections()
}
