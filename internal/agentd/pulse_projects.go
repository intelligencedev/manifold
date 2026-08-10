package agentd

import (
	"context"
	"fmt"
	"strings"

	"manifold/internal/projects"
	"manifold/internal/pulse"
)

const pulseLocalProjectName = "Pulse Tasks"

// ensurePulseScopeProject returns the project scheduled runs execute against,
// creating it on first use.
func (a *app) ensurePulseScopeProject(ctx context.Context, scopeID string) (string, error) {
	trimmedScopeID := strings.TrimSpace(scopeID)
	if trimmedScopeID == "" {
		return "", nil
	}
	if a.projectsService == nil {
		return "", fmt.Errorf("projects service unavailable")
	}

	projectName := pulseScopeProjectName(trimmedScopeID)
	pulseProjects, err := a.projectsService.ListProjectsByKindWithUsage(
		ctx,
		systemUserID,
		projects.ProjectKindPulse,
		false,
	)
	if err != nil {
		return "", fmt.Errorf("list projects: %w", err)
	}
	for _, project := range pulseProjects {
		if project.Name == projectName {
			return project.ID, nil
		}
	}

	project, err := a.projectsService.CreateProjectKind(ctx, systemUserID, projectName, projects.ProjectKindPulse)
	if err != nil {
		return "", fmt.Errorf("create project: %w", err)
	}
	return project.ID, nil
}

func pulseScopeProjectName(scopeID string) string {
	trimmedScopeID := strings.TrimSpace(scopeID)
	if trimmedScopeID == "" || trimmedScopeID == pulse.LocalRoomID {
		return pulseLocalProjectName
	}
	return pulseLocalProjectName + " " + trimmedScopeID
}
