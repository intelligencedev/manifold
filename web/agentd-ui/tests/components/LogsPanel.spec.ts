import { mount } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { nextTick, ref } from "vue";
import LogsPanel from "@/components/observability/LogsPanel.vue";

const data = ref({ source: "process", fileUnavailable: true });
vi.mock("@/composables/observability/useLogMetrics", () => ({
  useLogMetrics: () => ({ data, logRows: ref([]) }),
}));

it("shows log file failure independently of retained events and clears on recovery", async () => {
  const wrapper = mount(LogsPanel, {
    props: { timeRange: "1h" },
    global: { stubs: { DropdownSelect: true } },
  });
  expect(wrapper.get('[role="status"]').text()).toContain("cannot save logs");
  data.value = { source: "file", fileUnavailable: false };
  await nextTick();
  expect(wrapper.find('[role="status"]').exists()).toBe(false);
  wrapper.unmount();
});
