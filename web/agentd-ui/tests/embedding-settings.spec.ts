import { mount, flushPromises } from "@vue/test-utils";
import { describe, expect, it, vi, beforeEach } from "vitest";
import { ref } from "vue";
import EmbeddingSettings from "@/components/settings/EmbeddingSettings.vue";
import { namedSecretsKey } from "@/components/settings/namedSecretsInjection";
const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));
vi.mock("@/api/client", () => ({ apiClient: { get, put } }));
const active = {
  enabled: false,
  endpoint: "https://host.invalid",
  path: "/embed",
  model: "small",
  header: "Authorization",
  keyName: "saved",
};
const data = { revision: 3, active, next: active, dimensions: 4 };
async function openPanel() {
  const panel = mount(EmbeddingSettings, {
    global: {
      provide: { [namedSecretsKey as symbol]: ref([{ name: "saved" }]) },
    },
  });
  await flushPromises();
  return panel;
}
describe("embedding settings", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    get.mockResolvedValue({ data });
  });
  it("clears the credential when the endpoint changes and tests only on request", async () => {
    const panel = await openPanel();
    await panel.get("#embed-enabled").setValue(true);
    await panel.get("#embed-base").setValue("http://localhost:7070");
    expect((panel.get("select").element as HTMLSelectElement).value).toBe("");
    expect(put).not.toHaveBeenCalled();
    const next = {
      ...active,
      enabled: true,
      endpoint: "http://localhost:7070",
      keyName: "",
    };
    put.mockResolvedValue({ data: { ...data, revision: 4, next } });
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(put).toHaveBeenCalledWith(
      "/settings/embeddings",
      { revision: 3, next },
      expect.objectContaining({ signal: expect.anything() }),
    );
    expect(panel.text()).toContain("4 dimensions");
    expect(panel.text()).toContain("Restart required");
    expect(panel.emitted("saved")).toEqual([[3, 4]]);
  });
  it("keeps the draft on test failure and handles stale revisions without replay", async () => {
    const panel = await openPanel();
    await panel.get("#embed-enabled").setValue(true);
    put
      .mockRejectedValueOnce({
        response: { status: 422, data: { error: "private-marker" } },
      })
      .mockRejectedValueOnce({ response: { status: 409 } });
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(panel.text()).not.toContain("private-marker");
    expect(panel.get('[role="alert"]').text()).toContain("endpoint");
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(panel.text()).toContain("Reload");
    expect(panel.emitted("saved")).toBeUndefined();
    expect(put).toHaveBeenCalledTimes(2);
  });
});
