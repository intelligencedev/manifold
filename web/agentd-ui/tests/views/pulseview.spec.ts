import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/vue";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { queryClient } from "../setupTests";
import { confirmDialog } from "@/composables/dialogs";
import PulseView from "@/views/PulseView.vue";
import type { PulseTask } from "@/api/pulse";

vi.mock("@/composables/dialogs", () => ({ confirmDialog: vi.fn() }));
const pulseApiMocks = vi.hoisted(() => ({
  listPulseTasks: vi.fn(),
  createPulseTask: vi.fn(),
  updatePulseTask: vi.fn(),
  deletePulseTask: vi.fn(),
  setPulseTaskEnabled: vi.fn(),
  runPulseTaskNow: vi.fn(),
}));

vi.mock("@/api/pulse", () => pulseApiMocks);

const durableApiMocks = vi.hoisted(() => ({
  fetchDurableTask: vi.fn(),
  listDurableTasksPage: vi.fn(),
}));

vi.mock("@/api/durable", () => durableApiMocks);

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

  it("orders upcoming schedules by next run and excludes paused or due tasks", async () => {
    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({
        id: "later",
        title: "Later",
        nextRunAt: "2030-06-11T12:00:00Z",
      }),
      taskFixture({ id: "paused", title: "Paused", enabled: false }),
      taskFixture({ id: "due", title: "Due", due: true }),
      taskFixture({
        id: "first",
        title: "First",
        nextRunAt: "2030-06-10T12:00:00Z",
      }),
    ]);
    renderPulseView();
    await fireEvent.click(
      await screen.findByRole("button", { name: "Upcoming 2" }),
    );
    expect(
      screen
        .getByText("First")
        .compareDocumentPosition(screen.getByText("Later")) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("filters failed schedules without losing the full list", async () => {
    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({
        id: "failed",
        title: "Failed sync",
        lastRunStatus: "failed",
      }),
      taskFixture({
        id: "running",
        title: "Retry in progress",
        lastRunStatus: "failed",
        activeRunId: "run",
        activeRunStatus: "running",
      }),
    ]);
    renderPulseView();
    await screen.findByText("Retry in progress");
    await fireEvent.click(screen.getByRole("button", { name: "Failed 1" }));
    expect(screen.queryByText("Retry in progress")).toBeNull();
    expect(screen.getByText("Failed sync")).toBeInTheDocument();
    await fireEvent.click(screen.getByRole("button", { name: "All 2" }));
    expect(screen.getByText("Retry in progress")).toBeInTheDocument();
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

// The reported bug: a disabled task looked identical to an enabled one, so
// there was no way to tell a schedule had been paused.
describe("PulseView disabled depiction", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    queryClient.clear();
  });

  it("marks a disabled task as paused and says it will not run", async () => {
    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({ id: "off", title: "Paused task", enabled: false }),
      taskFixture({ id: "on", title: "Live task", enabled: true }),
    ]);

    renderPulseView();
    await screen.findByText("Paused task");

    const paused = taskCard("Paused task");
    expect(paused.className).toContain("pulse-card-disabled");
    expect(within(paused).getByText("Paused")).toBeInTheDocument();
    expect(within(paused).getByText("disabled")).toBeInTheDocument();
    // The next-run slot must not imply the schedule is still going to fire.
    expect(
      within(paused).getByText("paused — manual runs only"),
    ).toBeInTheDocument();
    expect(
      within(paused).getByRole("button", { name: "Run now" }),
    ).toBeEnabled();
    expect(
      within(paused).getByRole("button", { name: "Enable" }),
    ).toBeInTheDocument();

    const live = taskCard("Live task");
    expect(live.className).not.toContain("pulse-card-disabled");
    expect(within(live).queryByText("Paused")).toBeNull();
  });
});

// Clicking a card opens the detail pane: current config, an edit form, and the
// full result text rather than the two-line clamp on the card.
describe("PulseView detail pane", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    queryClient.clear();
    durableApiMocks.fetchDurableTask.mockResolvedValue({
      id: "durable-completed",
      status: "completed",
      result: { summary: "FULL RUN OUTPUT" },
    });
  });

  it("shows config, edit fields, and the full result for the clicked task", async () => {
    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({
        id: "completed",
        title: "Completed task",
        lastRunId: "durable-completed",
        lastRunStatus: "completed",
        lastResultSummary: "stored summary",
      }),
    ]);

    renderPulseView();
    await screen.findByText("Completed task");

    await fireEvent.click(taskCard("Completed task"));

    const pane = await screen.findByRole("complementary");
    expect(within(pane).getByText("Current configuration")).toBeInTheDocument();
    expect(within(pane).getByText("Edit task")).toBeInTheDocument();
    expect(within(pane).getByText("Latest result")).toBeInTheDocument();
    await waitFor(() => {
      expect(within(pane).getByText("FULL RUN OUTPUT")).toBeInTheDocument();
    });
  });

  it("saves a receiver edit without resubmitting the schedule", async () => {
    const original = taskFixture({
      id: "digest",
      title: "Daily digest",
      scheduleType: "daily_time",
      specificTime: "09:00",
      intervalSeconds: 0,
    });
    pulseApiMocks.listPulseTasks.mockResolvedValue([original]);
    pulseApiMocks.updatePulseTask.mockImplementation(async (_id, patch) => ({
      ...original,
      ...patch,
    }));

    renderPulseView();
    await screen.findByText("Daily digest");
    const card = taskCard("Daily digest");
    await fireEvent.click(card);
    const pane = await screen.findByRole("complementary");
    await fireEvent.update(
      within(pane).getByPlaceholderText("agent slug"),
      "news-agent",
    );
    await fireEvent.click(within(pane).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(pulseApiMocks.updatePulseTask).toHaveBeenCalledWith("digest", {
        routeTarget: "news-agent",
      });
      expect(within(pane).getByText("news-agent")).toBeInTheDocument();
      expect(within(card).getByText("→ news-agent")).toBeInTheDocument();
    });
    expect(pulseApiMocks.listPulseTasks).toHaveBeenCalledTimes(1);
  });

  it("allows a failed output request to be retried without re-running the task", async () => {
    durableApiMocks.fetchDurableTask.mockRejectedValueOnce(new Error("private"));
    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({ id: "recover", title: "Recovery", lastRunId: "previous", lastResultSummary: "saved" }),
    ]);
    renderPulseView();
    await screen.findByText("Recovery");
    await fireEvent.click(taskCard("Recovery"));
    const pane = within(await screen.findByRole("complementary"));
    await fireEvent.click(await pane.findByRole("button", { name: "Retry" }));
    expect(await pane.findByText("FULL RUN OUTPUT")).toBeInTheDocument();
    expect(pulseApiMocks.runPulseTaskNow).not.toHaveBeenCalled();
  });

  it("falls back to the stored summary when the run carries no output", async () => {
    durableApiMocks.fetchDurableTask.mockResolvedValue({
      id: "durable-completed",
      status: "completed",
    });
    pulseApiMocks.listPulseTasks.mockResolvedValue([
      taskFixture({
        id: "completed",
        title: "Completed task",
        lastRunId: "durable-completed",
        lastRunStatus: "completed",
        lastResultSummary: "stored summary",
      }),
    ]);

    renderPulseView();
    await screen.findByText("Completed task");
    await fireEvent.click(taskCard("Completed task"));

    const pane = await screen.findByRole("complementary");
    await waitFor(() => {
      expect(within(pane).getByText("stored summary")).toBeInTheDocument();
    });
  });
});

it("requires explicit review of the precise interrupted run", async () => {
  vi.clearAllMocks();
  queryClient.clear();
  const task = taskFixture({ reviewRunId: "prior", title: "Interrupted" });
  pulseApiMocks.listPulseTasks.mockResolvedValue([task]);
  pulseApiMocks.runPulseTaskNow.mockResolvedValue({
    ...task,
    reviewRunId: undefined,
    activeRunId: "next",
  });
  vi.mocked(confirmDialog)
    .mockResolvedValueOnce(false)
    .mockResolvedValueOnce(true);
  renderPulseView();
  const button = await screen.findByRole("button", { name: "Review run" });
  await fireEvent.click(button);
  expect(confirmDialog).toHaveBeenCalledOnce();
  expect(pulseApiMocks.runPulseTaskNow).not.toHaveBeenCalled();
  await fireEvent.click(button);
  await waitFor(() =>
    expect(pulseApiMocks.runPulseTaskNow).toHaveBeenCalledWith("task", "prior"),
  );
});

it("shows historical Pulse output separately from the latest result", async () => {
  pulseApiMocks.listPulseTasks.mockResolvedValue([taskFixture({id:"daily",title:"Daily digest"})]);
  durableApiMocks.listDurableTasksPage.mockResolvedValue({
    tasks: [{id:"older", params:{task_id:"daily"}, created_at:"2026-01-01T00:00:00Z",status:"completed"}],
    has_more:false,
  });
  durableApiMocks.fetchDurableTask.mockResolvedValue({id:"older",status:"completed",result:{summary:"Earlier output"}});
  renderPulseView();
  await screen.findByText("Daily digest");
  await fireEvent.click(screen.getByText("Scheduled run history"));
  await fireEvent.click(await screen.findByText(/Daily digest · .* · completed/));
  expect(await screen.findByText("Earlier output")).toBeInTheDocument();
  expect(screen.getByText("Discuss in a new chat")).toBeInTheDocument();
});
