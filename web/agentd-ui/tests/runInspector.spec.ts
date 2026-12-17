import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, it, vi, expect } from "vitest";
import { fetchEvents, type DiagnosticEvent } from "@/api/diagnostics";
import RunInspector from "@/components/overview/RunInspector.vue";

vi.mock("@/api/diagnostics", () => ({ fetchEvents: vi.fn() }));
const push = vi.hoisted(() => vi.fn());
vi.mock("vue-router", () => ({ useRouter: () => ({ push }) }));
const end: DiagnosticEvent = {
  event: "run.ended",
  event_id: "ev_end",
  run_id: "run_12",
  time: "2026-12-13T10:00:10Z",
  outcome: "failed",
  duration_ms: 10000,
  active_ms: 7000,
  queue_wait_ms: 3000,
  message: "Run ended.",
  error_code: "provider_timeout",
  recovery_action: "open_model_settings",
};
const opts = { props: { run: end, range: "24h" as const } };
const attempt = {
  ...end,
  event: "provider.attempt.ended",
  event_id: "ev_attempt",
  time: "2026-12-13T10:00:08Z",
  span_id: "span_private",
  message: "Provider attempt ended.",
  provider_try: 2,
  provider: "local",
  usage_state: "measured",
  input_tokens: 12,
  output_tokens: 4,
  cached_tokens: 7,
  reasoning_tokens: 2,
  level: "warn",
  component: "provider",
  parent_span_id: "span_outer",
  prompt: "secret-body",
};
const worker = {
  ...end,
  event: "run.state.changed",
  event_id: "ev_work",
  state: "executing",
  span_id: "span_outer",
  time: "2026-12-13T10:00:06Z",
};
beforeEach(() => {
  vi.resetAllMocks();
});
it("connects the run, work intervals, spans and redacted events across cursor pages", async () => {
  vi.mocked(fetchEvents)
    .mockResolvedValueOnce({
      events: [end, attempt, worker],
      partial: true,
      next: "older",
    })
    .mockResolvedValueOnce({
      events: [
        { ...worker, event_id: "ev_2" },
        {
          ...worker,
          event_id: "ev_1",
          state: "waiting_human",
          time: "2026-12-13T10:00:02Z",
        },
      ],
      partial: false,
    });
  const w = mount(RunInspector, opts);
  await flushPromises();
  expect(w.text()).toContain("3.00 s");
  expect(w.text()).toContain("7.00 s");
  expect(w.text()).toContain("Partial");
  expect(w.text()).toContain("Try 2");
  expect(w.text()).toContain("12 input");
  expect(w.text()).toContain("7 cached");
  expect(w.text()).toContain("2 reasoning");
  expect(w.text()).toContain("Span 2");
  expect(w.text()).toContain("Parent 1");
  await w.get('[aria-label="Inspect span"]').setValue("span_private");
  expect(w.findAll("ol li")).toHaveLength(1);
  const entry = w.get('[data-testid="log-entry"]');
  expect(entry.text()).toContain("provider.attempt.ended");
  expect(entry.text()).toContain("warn");
  expect(w.get('[data-testid="request-estimate"]').text()).toContain(
    "No estimate was recorded",
  );
  expect(w.text()).not.toContain("Estimated USD");
  for (const field of ["secret-body", "span_private", "run_12"])
    expect(w.text()).not.toContain(field);
  await w.get('[data-testid="older-events"]').trigger("click");
  await flushPromises();
  expect(vi.mocked(fetchEvents).mock.calls[1]?.[1]).toEqual({
    run: "run_12",
    cursor: "older",
    limit: 100,
  });
  expect(w.text()).toContain("Waiting for input");
  expect(w.text()).toContain("4.00 s");
  expect(w.text()).not.toContain("Try 2");
  await w.get('[data-testid="remedy"]').trigger("click");
  expect(push).toHaveBeenCalledWith({
    name: "settings",
    query: { section: "llm" },
  });
  w.unmount();
});
it("never expands a missing correlation into an unfiltered event list", async () => {
  const w = mount(RunInspector, {
    props: {
      range: "1h",
      run: { ...end, run_id: undefined, recovery_action: "private/path" },
    },
  });
  await flushPromises();
  expect(fetchEvents).not.toHaveBeenCalled();
  expect(w.text()).toContain("unavailable");
  expect(w.find('[data-testid="remedy"]').exists()).toBe(false);
  w.unmount();
});
it("retries only the failed detail request", async () => {
  vi.mocked(fetchEvents)
    .mockRejectedValueOnce(new Error("private-path"))
    .mockResolvedValueOnce({ events: [end], partial: false });
  const w = mount(RunInspector, opts);
  await flushPromises();
  expect(w.text()).not.toContain("private-path");
  await w.get('[data-testid="retry-events"]').trigger("click");
  await flushPromises();
  expect(fetchEvents).toHaveBeenCalledTimes(2);
  expect(w.text()).toContain("Trace links unavailable");
  w.unmount();
});

it("reports measured sleep separately and leaves unknown interruptions unestimated", async () => {
  vi.mocked(fetchEvents).mockResolvedValue({ events: [], partial: false });
  const w = mount(RunInspector, opts);
  await flushPromises();
  expect(w.text()).not.toContain("System sleep");
  await w.setProps({
    run: {
      ...end,
      resumed: true,
      active_ms: undefined,
      queue_wait_ms: undefined,
    },
  });
  expect(w.text()).toContain("Resumed run");
  expect(w.text()).not.toContain("System sleep");
  await w.setProps({
    run: {
      ...end,
      resumed: true,
      active_ms: undefined,
      queue_wait_ms: undefined,
      interrupted_ms: 4500,
    },
  });
  expect(w.text()).toContain("System sleep");
  expect(w.text()).toContain("4.50 s");
  w.unmount();
});

it("shows the frozen cost and request estimate of the focused provider call", async () => {
  const priced = {
    ...attempt,
    estimated_cost: 0.25,
    cost_currency: "EUR",
    request_estimates: {
      images: 0,
      tool_schemas: 700,
      tool_arguments: 12,
      fresh_tool_results: 90,
      replayed_tool_results: 3000,
      saved_tool_result_tokens: 400,
    },
  };
  vi.mocked(fetchEvents).mockResolvedValue({
    events: [priced, worker],
    partial: false,
  });
  const w = mount(RunInspector, {
    props: {
      range: "24h",
      run: { ...priced, event: "provider.attempt.ended" },
      focus: "ev_attempt",
    },
  });
  await flushPromises();
  expect(w.text()).toContain("Still running, or ended outside");
  expect(w.text()).not.toContain("Queue wait");
  expect(w.text()).toContain("Estimated EUR 0.25 at the rates then in effect");
  const estimate = w.get('[data-testid="request-estimate"]');
  expect(estimate.attributes("open")).toBeDefined();
  expect(estimate.findAll("tbody tr").map((row) => row.text())).toEqual([
    "Tool definitions ~700 tokens",
    "Tool call arguments ~12 tokens",
    "New tool results ~90 tokens",
    "Earlier tool results ~3,000 tokens",
    "Images ~0 tokens",
  ]);
  expect(estimate.text()).toContain("about 400 tokens");
  expect(w.get('[aria-label="Inspect span"]').element).toHaveProperty(
    "value",
    "span_private",
  );
  expect(w.find('[aria-current="true"]').exists()).toBe(true);
  expect(w.text()).toContain("12 input");
  w.unmount();
});
