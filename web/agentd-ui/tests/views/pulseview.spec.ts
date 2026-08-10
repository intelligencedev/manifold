import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/vue";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { queryClient } from "../setupTests";
import PulseView from "@/views/PulseView.vue";
import type { PulseTask } from "@/api/pulse";

const pulseApiMocks = vi.hoisted(() => ({
  listPulseTasks: vi.fn(),
  createPulseTask: vi.fn(),
  updatePulseTask: vi.fn(),
  deletePulseTask: vi.fn(),
  setPulseTaskEnabled: vi.fn(),
  runPulseTaskNow: vi.fn(),
}));

vi.mock("@/api/pulse", () => pulseApiMocks);

const RouterLinkStub = {
  props: ["to"],
  template:
    '<a :data-route-name="to && to.name" :data-task-id="to && to.params && to.params.taskId"><slot /></a>',
};

describe("PulseView durable run states", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    queryClient.clear();

    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({
        id: "queued",
        title: "Queued task",
        activeRunId: "durable-queued",
        activeRunStatus: "queued",
      }),
      taskFixture({
        id: "running",
        title: "Running task",
        activeRunId: "durable-running",
        activeRunStatus: "running",
      }),
      taskFixture({
        id: "waiting",
        title: "Waiting task",
        activeRunId: "durable-waiting",
        activeRunStatus: "waiting",
      }),
      taskFixture({
        id: "failed",
        title: "Failed task",
        lastRunId: "durable-failed",
        lastRunStatus: "failed",
      }),
      taskFixture({
        id: "completed",
        title: "Completed task",
        lastRunId: "durable-completed",
        lastRunStatus: "completed",
      }),
      taskFixture({
        id: "due",
        title: "Due task",
        due: true,
      }),
    ]);
  });

  it("renders durable task states, links, and active run button labels", async () => {
    render(PulseView, {
      global: {
        stubs: {
          RouterLink: RouterLinkStub,
        },
      },
    });

    await screen.findByText("Queued task");

    expectCardState("Queued task", "queued", "Queued…", true);
    expectCardState("Running task", "running", "Running…", true);
    expectCardState("Waiting task", "waiting", "Waiting…", true);
    expectCardState("Failed task", "failed", "Run now", false);
    expectCardState("Completed task", "completed", "Run now", false);
    expectCardState("Due task", "due", "Run now", false);

    await waitFor(() => {
      expect(durableRunLink("Queued task")).toMatchObject({
        routeName: "durable-task",
        taskId: "durable-queued",
      });
      expect(durableRunLink("Completed task")).toMatchObject({
        routeName: "durable-task",
        taskId: "durable-completed",
      });
    });
  });
});

describe("PulseView running depiction", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    queryClient.clear();
  });

  it("marks a running card with a progress rail, accent ring, and elapsed time", async () => {
    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({
        id: "running",
        title: "Running task",
        activeRunId: "durable-running",
        activeRunStatus: "running",
        activeRunQueuedAt: new Date(Date.now() - 42_000).toISOString(),
      }),
      taskFixture({ id: "idle", title: "Idle task" }),
    ]);

    renderPulseView();
    await screen.findByText("Running task");

    const running = taskCard("Running task");
    expect(running.className).toContain("pulse-card-running");
    expect(running.querySelector(".pulse-run-track")).not.toBeNull();
    // tolerate a second of render latency on a slow machine
    expect(within(running).getByText(/4[123]s/)).toBeInTheDocument();
    expect(within(running).getByText("in progress")).toBeInTheDocument();

    const idle = taskCard("Idle task");
    expect(idle.className).not.toContain("pulse-card-running");
    expect(idle.querySelector(".pulse-run-track")).toBeNull();
  });

  // Scheduled runs set the same fields as manual ones, so a card must depict a
  // run it never started itself.
  it("depicts a scheduled run the user did not trigger", async () => {
    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({
        id: "scheduled",
        title: "Scheduled task",
        activeRunId: "durable-scheduled",
        activeRunStatus: "running",
      }),
    ]);

    renderPulseView();
    await screen.findByText("Scheduled task");

    const card = taskCard("Scheduled task");
    expect(card.className).toContain("pulse-card-running");
    expect(within(card).getByText("running")).toBeInTheDocument();
    expect(
      within(card).getByRole("button", { name: "Running…" }),
    ).toBeDisabled();
    expect(pulseApiMocks.runPulseTaskNow).not.toHaveBeenCalled();
  });

  it("flips the clicked card to running without disabling the other cards", async () => {
    const idle = taskFixture({ id: "idle", title: "Idle task" });
    const target = taskFixture({ id: "target", title: "Target task" });
    const started = {
      ...target,
      activeRunId: "durable-target",
      activeRunStatus: "queued" as const,
    };
    // the server reports the queued run on subsequent polls too
    pulseApiMocks.listPulseTasks.mockResolvedValue([target, idle]);
    pulseApiMocks.runPulseTaskNow.mockImplementation(async () => {
      pulseApiMocks.listPulseTasks.mockResolvedValue([started, idle]);
      return started;
    });

    renderPulseView();
    await screen.findByText("Target task");

    await fireEvent.click(
      within(taskCard("Target task")).getByRole("button", { name: "Run now" }),
    );

    await waitFor(() => {
      const card = taskCard("Target task");
      expect(card.className).toContain("pulse-card-running");
      expect(
        within(card).getByRole("button", { name: "Queued…" }),
      ).toBeDisabled();
    });
    expect(pulseApiMocks.runPulseTaskNow).toHaveBeenCalledWith("target");

    // acting on one card must not disable every other card's run button
    expect(
      within(taskCard("Idle task")).getByRole("button", { name: "Run now" }),
    ).toBeEnabled();
  });
});

function renderPulseView() {
  return render(PulseView, {
    global: { stubs: { RouterLink: RouterLinkStub } },
  });
}

function expectCardState(
  title: string,
  state: string,
  buttonLabel: string,
  disabled: boolean,
) {
  const card = taskCard(title);
  expect(within(card).getByText(state)).toBeInTheDocument();
  const button = within(card).getByRole("button", { name: buttonLabel });
  if (disabled) {
    expect(button).toBeDisabled();
  } else {
    expect(button).toBeEnabled();
  }
}

function durableRunLink(title: string) {
  const link = within(taskCard(title))
    .getByText(/^Durable run:/)
    .closest("a");
  return {
    routeName: link?.getAttribute("data-route-name"),
    taskId: link?.getAttribute("data-task-id"),
  };
}

function taskCard(title: string) {
  const card = screen.getByText(title).closest(".halo-surface");
  if (!card) {
    throw new Error(`Task card not found for ${title}`);
  }
  return card as HTMLElement;
}

function taskFixture(overrides: Partial<PulseTask>): PulseTask {
  return {
    id: "task",
    routeTarget: "orchestrator",
    title: "Pulse task",
    prompt: "Summarize the current state",
    scheduleType: "interval",
    scheduleLabel: "Every 5m",
    intervalSeconds: 300,
    intervalHuman: "5m",
    enabled: true,
    due: false,
    lastRunAt: "",
    nextRunAt: "2026-06-10T12:05:00Z",
    nextRunHuman: "2026-06-10T12:05:00Z",
    createdAt: "2026-06-10T12:00:00Z",
    updatedAt: "2026-06-10T12:00:00Z",
    ...overrides,
  };
}
