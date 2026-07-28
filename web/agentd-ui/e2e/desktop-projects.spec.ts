import { expect, test } from "@playwright/test";

test("unmount removes a project immediately without touching the host folder", async ({
  page,
}) => {
  let mounted = true;
  let browserUnmountRequests = 0;
  const nativeUnmountRequests: Array<{ id: string; name: string }> = [];
  const activeProjectUpdates: string[] = [];
  const project = {
    id: "mounted-project",
    name: "Code",
    createdAt: "2026-07-21T00:00:00Z",
    updatedAt: "2026-07-21T00:00:00Z",
    sizeBytes: 128,
    files: 1,
    usageLoaded: true,
    mounted: true,
    rootPath: "/Users/operator/Code",
  };

  await page.route("**/projects", async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replace(
      "<html",
      '<html data-host="desktop"',
    );
    await route.fulfill({ response, body });
  });
  await page.exposeFunction(
    "__unmountProject",
    (projectID: string, projectName: string) => {
      nativeUnmountRequests.push({ id: projectID, name: projectName });
      mounted = false;
      return true;
    },
  );
  await page.addInitScript(() => {
    const callbacks: Record<string, (...data: unknown[]) => void> = {};
    const testWindow = window as Window & {
      runtime?: unknown;
      __unmountProject: (
        projectID: string,
        projectName: string,
      ) => Promise<boolean>;
      go?: {
        desktop?: {
          ProjectMounts?: {
            SelectAndMountProject(): Promise<null>;
            UnmountProject(
              projectID: string,
              projectName: string,
            ): Promise<boolean>;
          };
        };
      };
    };
    testWindow.runtime = {
      BrowserOpenURL() {},
      EventsOn(eventName: string, callback: (...data: unknown[]) => void) {
        callbacks[eventName] = callback;
        return () => delete callbacks[eventName];
      },
    };
    testWindow.go = {
      desktop: {
        ProjectMounts: {
          SelectAndMountProject: async () => null,
          UnmountProject: (projectID, projectName) =>
            testWindow.__unmountProject(projectID, projectName),
        },
      },
    };
  });
  await page.route("**/api/**", async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    if (request.method() === "GET" && pathname === "/api/setup/status") {
      await route.fulfill({ json: { ready: true } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/me") {
      await route.fulfill({ json: { name: "Local operator" } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/projects") {
      await route.fulfill({ json: { projects: mounted ? [project] : [] } });
      return;
    }
    if (
      request.method() === "GET" &&
      pathname === "/api/projects/mounted-project/tree"
    ) {
      await route.fulfill({ json: { entries: [] } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/me/preferences") {
      await route.fulfill({
        json: { activeProjectId: mounted ? project.id : "" },
      });
      return;
    }
    if (
      request.method() === "DELETE" &&
      pathname === "/api/projects/mounted-project/mount"
    ) {
      browserUnmountRequests += 1;
      mounted = false;
      await route.fulfill({ status: 204 });
      return;
    }
    if (
      request.method() === "POST" &&
      pathname === "/api/me/preferences/project"
    ) {
      const body = request.postDataJSON() as { projectId?: string };
      activeProjectUpdates.push(body.projectId ?? "");
      await route.fulfill({ json: { status: "ok" } });
      return;
    }
    await route.fulfill({ json: {} });
  });
  await page.goto("/projects");
  await expect(page.getByLabel("Project", { exact: true })).toHaveValue(
    project.id,
  );
  await page.getByRole("button", { name: "Unmount Code" }).click();

  await expect(page.getByLabel("Project", { exact: true })).toHaveValue("");
  await expect(page.getByText("No project selected")).toBeVisible();
  await expect
    .poll(() => nativeUnmountRequests)
    .toEqual([{ id: project.id, name: project.name }]);
  expect(browserUnmountRequests).toBe(0);
  await expect.poll(() => activeProjectUpdates).toContain("");
});

test("dropping a host folder mounts and selects it immediately", async ({
  page,
}) => {
  const mountedPaths: string[] = [];
  const activeProjectUpdates: string[] = [];
  const droppedProject = {
    id: "dropped-project",
    name: "Dropped code",
    createdAt: "2026-07-22T00:00:00Z",
    updatedAt: "2026-07-22T00:00:00Z",
    sizeBytes: 0,
    files: 0,
    usageLoaded: true,
    mounted: true,
    rootPath: "/Users/operator/DroppedCode",
  };

  await page.route("**/projects", async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replace(
      "<html",
      '<html data-host="desktop"',
    );
    await route.fulfill({ response, body });
  });
  await page.exposeFunction("__mountDroppedProject", (rootPath: string) => {
    mountedPaths.push(rootPath);
    return droppedProject;
  });
  await page.addInitScript(() => {
    const callbacks: Record<string, (...data: unknown[]) => void> = {};
    const testWindow = window as Window & {
      __mountDroppedProject: (rootPath: string) => Promise<unknown>;
      __triggerProjectDrop?: (paths: string[]) => void;
      runtime?: unknown;
      go?: unknown;
    };
    let fileDrop: ((x: number, y: number, paths: string[]) => void) | undefined;
    testWindow.runtime = {
      BrowserOpenURL() {},
      EventsOn(eventName: string, callback: (...data: unknown[]) => void) {
        callbacks[eventName] = callback;
        return () => delete callbacks[eventName];
      },
      OnFileDrop(
        callback: (x: number, y: number, paths: string[]) => void,
        useDropTarget: boolean,
      ) {
        if (useDropTarget) fileDrop = callback;
      },
      OnFileDropOff() {
        fileDrop = undefined;
      },
    };
    testWindow.go = {
      desktop: {
        ProjectMounts: {
          SelectAndMountProject: async () => null,
          MountDroppedProject: (rootPath: string) =>
            testWindow.__mountDroppedProject(rootPath),
          UnmountProject: async () => false,
        },
      },
    };
    testWindow.__triggerProjectDrop = (paths) => fileDrop?.(100, 100, paths);
  });
  await page.route("**/api/**", async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    if (request.method() === "GET" && pathname === "/api/setup/status") {
      await route.fulfill({ json: { ready: true } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/me") {
      await route.fulfill({ json: { name: "Local operator" } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/projects") {
      await route.fulfill({ json: { projects: [] } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/me/preferences") {
      await route.fulfill({ json: { activeProjectId: "" } });
      return;
    }
    if (
      request.method() === "GET" &&
      pathname === "/api/projects/dropped-project/tree"
    ) {
      await route.fulfill({ json: { entries: [] } });
      return;
    }
    if (
      request.method() === "POST" &&
      pathname === "/api/me/preferences/project"
    ) {
      const body = request.postDataJSON() as { projectId?: string };
      activeProjectUpdates.push(body.projectId ?? "");
      await route.fulfill({ json: { status: "ok" } });
      return;
    }
    await route.fulfill({ json: {} });
  });

  await page.goto("/projects");
  await expect(page.getByText("No project selected")).toBeVisible();
  await page.evaluate(() => {
    (
      window as Window & { __triggerProjectDrop?: (paths: string[]) => void }
    ).__triggerProjectDrop?.(["/Users/operator/DroppedCode"]);
  });

  await expect(page.getByLabel("Project", { exact: true })).toHaveValue(
    droppedProject.id,
  );
  await expect.poll(() => mountedPaths).toEqual([droppedProject.rootPath]);
  await expect.poll(() => activeProjectUpdates).toContain(droppedProject.id);
});
