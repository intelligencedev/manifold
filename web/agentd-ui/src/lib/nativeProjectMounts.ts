export interface MountedProjectResult {
  id: string;
  name: string;
  createdAt: string;
  updatedAt: string;
  sizeBytes: number;
  files: number;
  usageLoaded?: boolean;
  rootPath?: string;
  mounted?: boolean;
}

interface NativeProjectMountsBinding {
  SelectAndMountProject(): Promise<MountedProjectResult | null>;
  MountDroppedProject(rootPath: string): Promise<MountedProjectResult>;
  UnmountProject(projectID: string, projectName: string): Promise<boolean>;
}

interface NativeProjectMountsWindow {
  go?: {
    desktop?: {
      ProjectMounts?: NativeProjectMountsBinding;
    };
  };
}

export function nativeProjectMountsBinding(
  candidate: NativeProjectMountsWindow = window as NativeProjectMountsWindow,
): NativeProjectMountsBinding | undefined {
  if (
    typeof document === "undefined" ||
    document.documentElement.dataset.host !== "desktop"
  ) {
    return undefined;
  }
  return candidate.go?.desktop?.ProjectMounts;
}

export async function selectAndMountNativeProject(
  candidate?: NativeProjectMountsWindow,
): Promise<MountedProjectResult | null> {
  const binding = nativeProjectMountsBinding(candidate);
  if (!binding) return null;
  return binding.SelectAndMountProject();
}

export async function unmountNativeProject(
  projectID: string,
  projectName: string,
  candidate?: NativeProjectMountsWindow,
): Promise<boolean> {
  const binding = nativeProjectMountsBinding(candidate);
  if (!binding) {
    throw new Error("Native project controls are unavailable.");
  }
  return binding.UnmountProject(projectID, projectName);
}

export interface NativeProjectFolderDropRuntime {
  OnFileDrop(
    callback: (x: number, y: number, paths: string[]) => void,
    useDropTarget: boolean,
  ): void;
  OnFileDropOff(): void;
}

interface NativeProjectFolderDropOptions {
  host: "web" | "desktop";
  runtime?: NativeProjectFolderDropRuntime;
  candidate?: NativeProjectMountsWindow;
  mounted(project: MountedProjectResult): void | Promise<void>;
  failed(error: Error): void;
  pending?(pending: boolean): void;
}

export function connectNativeProjectFolderDrop(
  options: NativeProjectFolderDropOptions,
): () => void {
  const binding = nativeProjectMountsBinding(options.candidate);
  if (
    options.host !== "desktop" ||
    !options.runtime ||
    !binding ||
    typeof options.runtime.OnFileDrop !== "function" ||
    typeof options.runtime.OnFileDropOff !== "function" ||
    typeof binding.MountDroppedProject !== "function"
  ) {
    return () => {};
  }

  let active = true;
  let mounting = false;
  options.runtime.OnFileDrop((_x, _y, paths) => {
    if (!active) return;
    if (mounting) {
      options.failed(
        new Error("Wait for the current folder to finish mounting."),
      );
      return;
    }
    if (paths.length !== 1 || typeof paths[0] !== "string" || !paths[0]) {
      options.failed(new Error("Drop one folder at a time."));
      return;
    }

    mounting = true;
    options.pending?.(true);
    void binding
      .MountDroppedProject(paths[0])
      .then((project) => {
        if (active) return options.mounted(project);
      })
      .catch((error: unknown) => {
        if (!active) return;
        options.failed(
          error instanceof Error
            ? error
            : new Error(
                typeof error === "string" && error
                  ? error
                  : "Failed to mount folder.",
              ),
        );
      })
      .finally(() => {
        mounting = false;
        if (active) options.pending?.(false);
      });
  }, true);

  return () => {
    active = false;
    options.runtime?.OnFileDropOff();
  };
}
