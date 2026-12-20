//go:build !darwin

package computeruse

import (
	"context"
	"os"
)

func checkOwnership(_ os.FileInfo, _ DriverTrustConfig) error {
	return nil
}

func verifyPlatformSignature(_ context.Context, _ string, cfg DriverTrustConfig, rep *TrustReport) error {
	rep.PlatformNote = "macOS codesign verification unavailable on this platform"
	if cfg.Profile == "release" && (cfg.ExpectedTeamID != "" || cfg.RequireHardenedRuntime) {
		rep.SignatureChecked = false
		rep.SignatureValid = false
	}
	return nil
}
