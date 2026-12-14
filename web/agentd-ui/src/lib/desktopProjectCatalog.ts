import type { ProjectSummary } from "@/api/client";
import { isDesktop, onNativeEvent } from "@/lib/native";

export const desktopProjectMountedEvent = "manifold:project-mounted";

interface DesktopProjectCatalogOptions {
  register(project: ProjectSummary): void;
  setCurrent(projectID: string): Promise<void>;
}

function isProjectSummary(value: unknown): value is ProjectSummary {
  if (!value || typeof value !== "object") return false;
  const project = value as Partial<ProjectSummary>;
  return (
    typeof project.id === "string" &&
    project.id.length > 0 &&
    typeof project.name === "string" &&
    project.name.length > 0
  );
}

export function connectDesktopProjectCatalog(
  options: DesktopProjectCatalogOptions,
): () => void {
  if (!isDesktop()) return () => {};

  return onNativeEvent(desktopProjectMountedEvent, (project) => {
    if (!isProjectSummary(project)) return;
    options.register(project);
    void options.setCurrent(project.id);
  });
}
