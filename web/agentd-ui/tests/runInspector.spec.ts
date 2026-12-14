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
  expect(w.get("details").text()).toContain("provider.attempt.ended");
  expect(w.get("details").text()).toContain("warn");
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
