import { mount } from "@vue/test-utils";
import { describe, expect, it, vi } from "vitest";
import AppSidebar from "@/components/ui/AppSidebar.vue";

const mockRoutes = [
  { name: "chat", meta: { nav: true, label: "Chat" } },
  { name: "realtime", meta: { nav: true, label: "Realtime" } },
  { name: "projects", meta: { nav: true, label: "Projects" } },
  { name: "agents", meta: { nav: true, label: "Agents", workspace: "Build" } },
  { name: "playground", meta: { nav: true, label: "Playground", workspace: "Build" } },
  { name: "decisions", meta: { nav: true, label: "Decisions", workspace: "Build" } },
  { name: "flow", meta: { nav: true, label: "Flow", workspace: "Build" } },
  { name: "overview", meta: { nav: true, label: "Overview", workspace: "Operate" } },
  { name: "pulse", meta: { nav: true, label: "Pulse", workspace: "Operate" } },
  { name: "durable", meta: { nav: true, label: "Durable", workspace: "Operate" } },
  { name: "beliefs", meta: { nav: true, label: "Beliefs", workspace: "Operate" } },
  { name: "settings", meta: { label: "Settings" } },
];

vi.mock("vue-router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("vue-router")>();
  return {
    ...actual,
    useRoute: () => ({
      name: "chat",
      meta: {},
      matched: [{ name: "chat" }],
    }),
    useRouter: () => ({
      getRoutes: () => mockRoutes,
    }),
  };
});

describe("AppSidebar", () => {
  it("expands Build and Operate sections by default and allows collapsing them", async () => {
    const wrapper = mount(AppSidebar, {
      props: { collapsed: false },
      global: {
        stubs: {
          RouterLink: {
            template: "<a><slot /></a>",
          },
        },
      },
    });

    const buildToggle = wrapper
      .findAll("button")
      .find((b) => b.text().includes("Build"));
    const operateToggle = wrapper
      .findAll("button")
      .find((b) => b.text().includes("Operate"));

    expect(buildToggle).toBeDefined();
    expect(operateToggle).toBeDefined();
    expect(buildToggle!.attributes("aria-expanded")).toBe("true");
    expect(operateToggle!.attributes("aria-expanded")).toBe("true");

    const sections = wrapper.findAll("section");
    const buildList = sections
      .find((s) => s.text().includes("Agents"))!
      .get("div");
    const operateList = sections
      .find((s) => s.text().includes("Overview"))!
      .get("div");
    expect((buildList.element as HTMLElement).style.display).not.toBe("none");
    expect((operateList.element as HTMLElement).style.display).not.toBe("none");

    // Clicking toggles collapse cleanly.
    await buildToggle!.trigger("click");
    expect(buildToggle!.attributes("aria-expanded")).toBe("false");
    expect((buildList.element as HTMLElement).style.display).toBe("none");

    await operateToggle!.trigger("click");
    expect(operateToggle!.attributes("aria-expanded")).toBe("false");
    expect((operateList.element as HTMLElement).style.display).toBe("none");
  });
});
