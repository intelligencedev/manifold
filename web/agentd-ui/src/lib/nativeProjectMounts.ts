import {
  ProjectMounts,
  isDesktop,
  onNativeEvent,
  type MountedProject,
} from "@/lib/native";

export const projectDropEvent = "manifold:project-drop" as const;

/** Progress of a folder dropped on the window. The native side mounts it. */
interface ProjectDrop {
  pending: boolean;
  project?: MountedProject;
  error?: string;
}

interface ProjectDropOptions {
  mounted(project: MountedProject): void | Promise<void>;
  failed(message: string): void;
  pending(pending: boolean): void;
}

export async function selectAndMountNativeProject(): Promise<MountedProject | null> {
  if (!isDesktop()) return null;
  return ProjectMounts.SelectAndMountProject();
}

export async function unmountNativeProject(
  projectID: string,
  projectName: string,
): Promise<boolean> {
  if (!isDesktop()) {
    throw new Error("Native project controls are unavailable.");
  }
  return ProjectMounts.UnmountProject(projectID, projectName);
}

export function connectNativeProjectFolderDrop(
  options: ProjectDropOptions,
): () => void {
  if (!isDesktop()) return () => {};

  return onNativeEvent(projectDropEvent, (data) => {
    const drop = data as ProjectDrop;
    options.pending(drop.pending);
    if (drop.error) options.failed(drop.error);
    if (drop.project) void options.mounted(drop.project);
  });
}
