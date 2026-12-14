import { expect, test } from "./support/app";
import { useDesktop } from "./support/native";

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

  await useDesktop(page, "/projects", {
    "ProjectMounts.UnmountProject": (id: string, name: string) => {
      nativeUnmountRequests.push({ id, name });
      mounted = false;
      return true;
    },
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
    if (request.method() === "GET" && pathname === "/api/settings/active-project") {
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
      request.method() === "PUT" &&
      pathname === "/api/settings/active-project"
    ) {
      const body = request.postDataJSON() as { activeProjectId?: string };
      activeProjectUpdates.push(body.activeProjectId ?? "");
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

  const desktop = await useDesktop(page, "/projects");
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
    if (request.method() === "GET" && pathname === "/api/settings/active-project") {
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
      request.method() === "PUT" &&
      pathname === "/api/settings/active-project"
    ) {
      const body = request.postDataJSON() as { activeProjectId?: string };
      activeProjectUpdates.push(body.activeProjectId ?? "");
      await route.fulfill({ json: { status: "ok" } });
      return;
    }
    await route.fulfill({ json: {} });
  });

  await page.goto("/projects");
  await expect(page.getByText("No project selected")).toBeVisible();
  await expect(page.locator("[data-file-drop-target]")).toBeVisible();
  await desktop.emit("manifold:project-drop", { pending: true });
  await desktop.emit("manifold:project-drop", {
    pending: false,
    project: droppedProject,
  });

  await expect(page.getByLabel("Project", { exact: true })).toHaveValue(
    droppedProject.id,
  );
  await expect.poll(() => activeProjectUpdates).toContain(droppedProject.id);
});
