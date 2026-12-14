package agentd

import (
	"io/fs"
	"path/filepath"

	"github.com/rs/zerolog/log"

	"manifold/assets"
	"manifold/internal/skills"
)

// Only a legacy host publishing discovery can support the old control
// skill. Fresh private profiles must never advertise a shell entry point.
func installBundledSkills(home string, legacy bool) {
	bundle := assets.DesktopSkills
	if legacy {
		bundle = assets.Skills
	}
	sub, err := fs.Sub(bundle, "skills")
	if err != nil {
		log.Warn().Err(err).Msg("bundled_skills_fs_unavailable")
		return
	}
	names, err := skills.InstallBundledSkills(sub, filepath.Join(home, "skills"))
	if err != nil {
		log.Warn().Err(err).Msg("bundled_skills_install_failed")
		return
	}
	log.Info().Strs("skills", names).Msg("bundled_skills_installed")
}
