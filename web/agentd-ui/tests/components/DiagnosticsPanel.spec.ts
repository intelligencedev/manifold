import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/vue";
import { flushPromises } from "@vue/test-utils";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import SettingsView from "@/views/SettingsView.vue";
import { resetNative, Diagnostics } from "../support/native";

vi.mock("@/stores/theme", () => ({
  useThemeStore: () => ({ options: [], selection: "system" }),
}));
vi.mock("@/api/clientCore", () => ({
  apiClient: {
    get: vi.fn(async (path: string) => {
      if (path === "/settings/pricing") return { data: { revision: 0, rules: [] } };
      if (path === "/settings/logging") return { data: { revision: 0, level: "info" } };
      throw new Error("Unexpected settings request");
    }),
  },
}));
vi.mock("@/api/client", () => ({
  fetchAgentdSettings: vi.fn(() => new Promise(() => {})),
  fetchProviderOAuthAccounts: vi.fn().mockResolvedValue([]),
  listSpecialistDefaults: vi.fn().mockResolvedValue({}),
}));
vi.mock("@/api/secrets", () => ({
  listNamedSecrets: vi.fn().mockResolvedValue([]),
}));

const status = {
  available: true,
  days: 30,
  paused: false,
  events: 12,
  logFiles: 3,
  logBytes: 2621440,
  logAvailable: true,
  observations: 32,
  bytes: 1048576,
  dropped: 0,
  degraded: false,
};
const click = async (name: string) => {
  await fireEvent.click(screen.getByRole("button", { name }));
  await flushPromises();
};
beforeEach(() => {
  resetNative("desktop");
  Diagnostics.History.mockResolvedValue(status);
});
afterEach(cleanup);
async function open() {
  render(SettingsView);
  await flushPromises();
  await click("Diagnostics");
}

it("keeps diagnostic controls independent of the global settings form", async () => {
  await open();
  expect(screen.queryByRole("button", { name: "Save Changes" })).toBeNull();
  expect(screen.getByText(/1.00 MiB/)).toBeVisible();
  await fireEvent.update(screen.getByLabelText("Keep summaries"), "1");
  await fireEvent.click(screen.getByLabelText("Pause new event detail"));
  await click("Apply retention");
  expect(Diagnostics.History).toHaveBeenCalledOnce();
  await click("Confirm shorter retention");
  expect(Diagnostics.History).toHaveBeenLastCalledWith("update", 1, true);
  await click("Clear history");
  await click("Cancel");
  expect(Diagnostics.History).toHaveBeenCalledTimes(2);
  await click("Clear history");
  await click("Confirm clear");
  expect(Diagnostics.History).toHaveBeenLastCalledWith("clear", 0, false);
});

it("requires the visible preview and discards it when the range changes", async () => {
  await open();
  Diagnostics.Preview.mockResolvedValue('{"events":[]}');
  await click("Preview report");
  expect(screen.getByText('{"events":[]}')).toBeVisible();
  expect(Diagnostics.Save).not.toHaveBeenCalled();
  await fireEvent.update(screen.getByLabelText("Report period"), "7d");
  expect(screen.queryByText('{"events":[]}')).toBeNull();
  await click("Preview report");
  expect(Diagnostics.Preview).toHaveBeenLastCalledWith("7d");
  Diagnostics.Save.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
  await click("Save report…");
  expect(Diagnostics.Save).toHaveBeenCalledWith('{"events":[]}');
  await click("Save report…");
  expect(screen.queryByText('{"events":[]}')).toBeNull();
  expect(
    within(screen.getByRole("region", { name: "Local diagnostics" })).getByRole(
      "status",
    ),
  ).toHaveTextContent("Report saved");
});

it("retries local access and hides private errors", async () => {
  Diagnostics.History.mockRejectedValueOnce(new Error("private path"));
  await open();
  expect(screen.getByRole("alert")).not.toHaveTextContent("private");
  await click("Retry access");
  expect(Diagnostics.History).toHaveBeenLastCalledWith("retry", 0, false);
  expect(screen.getByText(/1.00 MiB/)).toBeVisible();
});

it("can reveal the local log without forwarding a path or saving anything", async () => {
  Diagnostics.RevealLog.mockRejectedValueOnce(
    new Error("fixture-private-path"),
  );
  await open();
  expect(screen.getByText(/3 local logs/)).toHaveTextContent("2.50 MiB");
  await click("Show log in folder");
  expect(Diagnostics.RevealLog).toHaveBeenCalledWith();
  expect(screen.getByRole("alert")).not.toHaveTextContent("private");
  await click("Show log in folder");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(Diagnostics.Save).not.toHaveBeenCalled();
});
it("keeps diagnostics history available when log access fails", async () => {
  Diagnostics.History.mockResolvedValueOnce({ ...status, logAvailable: false });
  await open();
  expect(
    screen.queryByRole("button", { name: "Show log in folder" }),
  ).toBeNull();
  expect(screen.getByText(/Local log files unavailable/)).toBeVisible();
  expect(screen.getByLabelText("Keep summaries")).toBeEnabled();
});
