package desktop

import "testing"

// EnableWebViewMediaCapture runs during desktop startup and reaches into the
// Objective-C runtime, so it must stay safe when the webview class is absent
// (this test binary does not link Wails) and safe to call more than once. The
// installation itself is exercised against the real WailsContext class in the
// packaged app, where startup logs a failure.
func TestEnableWebViewMediaCaptureIsSafeAndRepeatable(t *testing.T) {
	first := EnableWebViewMediaCapture()
	second := EnableWebViewMediaCapture()

	if first != second {
		t.Fatalf("repeat calls disagreed: first=%v second=%v", first, second)
	}
}
