import type { ProjectSummary } from "@/api/client";

export const desktopProjectMountedEvent = "manifold:project-mounted";

export interface DesktopProjectCatalogRuntime {
  EventsOn(
    eventName: string,
    callback: (...data: unknown[]) => void,
  ): () => void;
}

interface DesktopProjectCatalogOptions {
  host: "web" | "desktop";
  runtime?: DesktopProjectCatalogRuntime;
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
  if (options.host !== "desktop" || !options.runtime) return () => {};

  return options.runtime.EventsOn(desktopProjectMountedEvent, (project) => {
    if (!isProjectSummary(project)) return;
    options.register(project);
    void options.setCurrent(project.id);
  });
}
