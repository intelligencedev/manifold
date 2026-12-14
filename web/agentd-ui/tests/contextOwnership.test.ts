import { mount } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { useContextInspector } from "@/composables/chat/useContextInspector";
import { contextMetricsFromEvent } from "@/stores/chatContextMetrics";
import TokenGaugeRail from "@/components/chat/TokenGaugeRail.vue";
import { fetchChatLLMRequests, fetchLLMRequestContext } from "@/api/chat";
import type { ChatLLMRequestContext } from "@/types/chat";

vi.mock("@/api/chat", () => ({
  fetchChatLLMRequests: vi.fn(),
  fetchLLMRequestContext: vi.fn(),
}));

const sample = (id: string): ChatLLMRequestContext => ({
  id,
  model: "mock",
  redacted: true,
  createdAt: "",
  payload: {},
});
it("ignores a late list from another session and discards detail on close", async () => {
  const inspector = useContextInspector();
  let finish!: (items: ChatLLMRequestContext[]) => void;
  vi.mocked(fetchChatLLMRequests)
    .mockReturnValueOnce(
      new Promise((resolve) => {
        finish = resolve;
      }),
    )
    .mockResolvedValueOnce([sample("b")]);
  vi.mocked(fetchLLMRequestContext).mockResolvedValue(sample("b"));
  const first = inspector.inspect("old", "one");
  await inspector.inspect("current", "two");
  finish([sample("a")]);
  await first;
  expect(inspector.requests.value.map((r) => r.id)).toEqual(["b"]);
  expect(inspector.selectedRequestId.value).toBe("b");
  inspector.close();
  expect(inspector.selectedContext.value).toBeNull();
  expect(inspector.requests.value).toEqual([]);
  expect(inspector.sessionId.value).toBe("");
});

it("discards a superseded request failure even if the transport ignores cancellation", async () => {
  const inspector = useContextInspector();
  let fail!: (error: Error) => void;
  vi.mocked(fetchChatLLMRequests).mockResolvedValueOnce([
    sample("old"),
    sample("new"),
  ]);
  vi.mocked(fetchLLMRequestContext)
    .mockReturnValueOnce(
      new Promise((_, reject) => {
        fail = reject;
      }),
    )
    .mockResolvedValueOnce(sample("new"));
  const pending = inspector.inspect("a", "b");
  await Promise.resolve();
  await inspector.selectRequest("new");
  fail(new Error("private detail"));
  await pending;
  expect(inspector.error.value).toBe("");
  expect(inspector.selectedContext.value?.id).toBe("new");
});

it("shows known estimates without adding them to measured tokens or inventing missing members", () => {
  const metrics = contextMetricsFromEvent({
    type: "context_metrics",
    input_tokens: 87,
    context_window: 1000,
    summary_threshold: 900,
    request_token_estimates: { images: 0, tool_schemas: 14 },
  })!;
  const gauge = mount(TokenGaugeRail, { props: { metrics } });
  expect(gauge.attributes("aria-valuenow")).toBe("87");
  expect(gauge.attributes("aria-valuetext")).toContain(
    "Estimated image tokens 0",
  );
  expect(gauge.attributes("title")).toContain(
    "Estimated tool schema tokens 14",
  );
  expect(gauge.attributes("title")).not.toContain("Estimated tool argument");
});
