//go:build darwin

package computeruse

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func checkOwnership(info os.FileInfo, cfg DriverTrustConfig) error {
	if !cfg.RequireOwnerCheck && !cfg.CheckOwnerUID {
		return nil
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: unable to read file ownership", ErrDriverTrustFailed)
	}
	uid := int(st.Uid)
	if cfg.CheckOwnerUID {
		if uid != cfg.ExpectedUID {
			return fmt.Errorf("%w: unexpected owner uid %d (want %d)", ErrDriverTrustFailed, uid, cfg.ExpectedUID)
		}
		return nil
	}
	if uid != 0 && uid != os.Getuid() {
		return fmt.Errorf("%w: unexpected owner uid %d (want root or %d)", ErrDriverTrustFailed, uid, os.Getuid())
	}
	return nil
}

func verifyPlatformSignature(ctx context.Context, path string, cfg DriverTrustConfig, rep *TrustReport) error {
	verifyCmd := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", path)
	verifyCmd.Env = MinimalEnv(nil)
	var verifyOut bytes.Buffer
	verifyCmd.Stdout = &verifyOut
	verifyCmd.Stderr = &verifyOut
	rep.SignatureChecked = true
	if err := verifyCmd.Run(); err != nil {
		return fmt.Errorf("%w: codesign --verify failed: %s", ErrDriverTrustFailed, strings.TrimSpace(verifyOut.String()))
	}
	rep.SignatureValid = true

	infoCmd := exec.CommandContext(ctx, "/usr/bin/codesign", "-dv", "--verbose=4", path)
	infoCmd.Env = MinimalEnv(nil)
	var infoOut bytes.Buffer
	infoCmd.Stdout = &infoOut
	infoCmd.Stderr = &infoOut
	if err := infoCmd.Run(); err != nil {
		return fmt.Errorf("%w: codesign -dv failed: %s", ErrDriverTrustFailed, strings.TrimSpace(infoOut.String()))
	}

	parsed := parseCodesignOutput(infoOut.String())
	rep.Identifier = parsed.Identifier
	rep.TeamID = parsed.TeamID
	rep.HardenedRuntime = parsed.HardenedRuntime
	rep.Notarized = parsed.Notarized

	if cfg.ExpectedIdentifier != "" && rep.Identifier != cfg.ExpectedIdentifier {
		return fmt.Errorf("%w: identifier mismatch (got %q, want %q)", ErrDriverTrustFailed, rep.Identifier, cfg.ExpectedIdentifier)
	}
	if cfg.ExpectedTeamID != "" && rep.TeamID != cfg.ExpectedTeamID {
		return fmt.Errorf("%w: team ID mismatch (got %q, want %q)", ErrDriverTrustFailed, rep.TeamID, cfg.ExpectedTeamID)
	}
	if cfg.RequireHardenedRuntime && !rep.HardenedRuntime {
		return fmt.Errorf("%w: helper missing hardened runtime flag", ErrDriverTrustFailed)
	}
	return nil
}

type codesignFields struct {
	Identifier      string
	TeamID          string
	HardenedRuntime bool
	Notarized       bool
}

func parseCodesignOutput(out string) codesignFields {
	var f codesignFields
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Identifier="):
			f.Identifier = strings.TrimPrefix(line, "Identifier=")
		case strings.HasPrefix(line, "TeamIdentifier="):
			f.TeamID = strings.TrimPrefix(line, "TeamIdentifier=")
		case strings.HasPrefix(line, "CodeDirectory ") && strings.Contains(line, "(runtime)"):
			f.HardenedRuntime = true
		case strings.HasPrefix(line, "Notarization Ticket=stapled"):
			f.Notarized = true
		}
	}
	return f
}
