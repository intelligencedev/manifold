import { fireEvent, render, waitFor } from "@testing-library/vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { projectDropEvent } from "@/lib/nativeProjectMounts";
import { flushPromises } from "@vue/test-utils";
import MarkdownPreview from "@/components/projects/MarkdownPreview.vue";
import ProjectsView from "@/views/ProjectsView.vue";
import { emitNative, nativeListeners, resetNative } from "../support/native";

const apiMocks = vi.hoisted(() => ({
  fetchProjectFileText: vi.fn(async (_id: string, path: string) =>
    path === "README.md"
      ? "# Diagram\n\n```mermaid\ngraph TD\n  A-->B\n```"
      : "",
  ),
  projectFileUrl: vi.fn(
    (id: string, path: string) =>
      `/api/projects/${encodeURIComponent(id)}/files?path=${encodeURIComponent(path)}`,
  ),
  deleteProject: vi.fn(async () => {}),
}));

const dialogMocks = vi.hoisted(() => ({
  confirmDialog: vi.fn(async () => true),
  alertDialog: vi.fn(async () => {}),
  promptDialog: vi.fn(async () => null),
}));

vi.mock("@/composables/dialogs", () => dialogMocks);

const mermaidMocks = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(async () => ({
    svg: '<svg viewBox="0 0 100 50"><g>diagram</g><script>bad()</script></svg>',
  })),
}));

vi.mock("@/api/client", () => ({
  listProjects: async () => [
    {
      id: "proj-1",
      name: "codeqa",
      createdAt: "2026-02-12T12:00:00Z",
      updatedAt: "2026-02-12T12:00:00Z",
      sizeBytes: 44100,
      files: 5,
    },
  ],
  createProject: async (name: string) => ({
    id: "proj-2",
    name,
    createdAt: "2026-02-13T12:00:00Z",
    updatedAt: "2026-02-13T12:00:00Z",
    sizeBytes: 0,
    files: 0,
  }),
  listProjectTree: async (_id: string, path = ".") => {
    if (!path || path === ".") {
      return [
        {
          name: "src",
          path: "src",
          isDir: true,
          sizeBytes: 0,
          modTime: "2026-02-13T12:00:00Z",
        },
        {
          name: "README.md",
          path: "README.md",
          isDir: false,
          sizeBytes: 56,
          modTime: "2026-02-13T12:00:00Z",
        },
      ];
    }
    return [];
  },
  deletePath: async () => {},
  deleteProject: apiMocks.deleteProject,
  unmountProject: async () => {},
  createDir: async () => {},
  moveProjectPath: async () => {},
  fetchProjectFileText: apiMocks.fetchProjectFileText,
  saveProjectFileText: async () => {},
  setActiveProject: async () => {},
  getUserPreferences: async () => ({ activeProjectId: "proj-1" }),
  projectFileUrl: apiMocks.projectFileUrl,
}));

vi.mock("mermaid", () => ({
  default: mermaidMocks,
}));

describe("ProjectsView", () => {
  beforeEach(() => {
    resetNative("web");
    apiMocks.fetchProjectFileText.mockClear();
    apiMocks.projectFileUrl.mockClear();
    apiMocks.deleteProject.mockClear();
    dialogMocks.confirmDialog.mockClear();
    mermaidMocks.initialize.mockClear();
    mermaidMocks.render.mockClear();
  });

  afterEach(() => {
    document.documentElement.removeAttribute("data-host");
  });

  it("ignores a late diagram when the preview source changes", async () => {
    let finish!: (result: { svg: string }) => void;
    mermaidMocks.render.mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    const { container, rerender } = render(MarkdownPreview, {
      props: { source: "~~~mermaid\ngraph TD\nA-->B\n~~~" },
    });
    await waitFor(() => expect(mermaidMocks.render).toHaveBeenCalledOnce());
    await rerender({ source: "Next file" });
    finish({ svg: "<svg><text>stale</text></svg>" });
    await flushPromises();
    expect(container.textContent).toContain("Next file");
    expect(container.querySelector("svg")).toBeNull();
  });

  it("renders mermaid fences in markdown preview", async () => {
    const { findByText, findByRole, container } = render(ProjectsView);

    await fireEvent.click(await findByText("README.md"));
    await fireEvent.click(
      await findByRole("button", {
        name: "Markdown",
      }),
    );

    await waitFor(() => {
      expect(mermaidMocks.initialize).toHaveBeenCalledWith(
        expect.objectContaining({
          securityLevel: "strict",
          startOnLoad: false,
          theme: "base",
          htmlLabels: false,
          themeVariables: expect.objectContaining({
            nodeTextColor: expect.any(String),
            primaryTextColor: expect.any(String),
            textColor: expect.any(String),
          }),
        }),
      );
      expect(mermaidMocks.render).toHaveBeenCalledWith(
        expect.stringMatching(/^manifold-mermaid-/),
        expect.stringContaining("graph TD"),
      );
    });

    await waitFor(() => {
      expect(
        container.querySelector(".md-mermaid-rendered img.md-mermaid-img"),
      ).toBeTruthy();
    });
    expect(container.querySelector(".md-mermaid-rendered script")).toBeNull();
  });

  it("mounts a dropped desktop folder and selects it immediately", async () => {
    resetNative("desktop");
    const droppedProject = {
      id: "project-drop",
      name: "Dropped code",
      createdAt: "2026-07-22T00:00:00Z",
      updatedAt: "2026-07-22T00:00:00Z",
      sizeBytes: 0,
      files: 0,
      mounted: true,
    };
    const view = render(ProjectsView);
    await view.findByText("codeqa");
    expect(
      view.container.querySelector("[data-file-drop-target]"),
    ).toBeTruthy();
    emitNative(projectDropEvent, { pending: true });
    emitNative(projectDropEvent, { pending: false, project: droppedProject });

    await waitFor(() => {
      expect(view.getByText("Dropped code")).toBeTruthy();
    });
    view.unmount();
    expect(nativeListeners(projectDropEvent)).toBe(0);
  });

  it("deletes a non-mounted managed project after confirmation", async () => {
    const view = render(ProjectsView);
    const deleteBtn = await view.findByRole("button", { name: "Delete codeqa" });
    await fireEvent.click(deleteBtn);

    await waitFor(() => {
      expect(dialogMocks.confirmDialog).toHaveBeenCalledOnce();
      expect(apiMocks.deleteProject).toHaveBeenCalledWith("proj-1");
    });
  });
});
