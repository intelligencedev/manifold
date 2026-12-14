import { cleanup, fireEvent, render, screen } from "@testing-library/vue";
import { flushPromises } from "@vue/test-utils";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import SettingsView from "@/views/SettingsView.vue";
import { resetNative, StorageCheck, Backups } from "../support/native";

vi.mock("@/stores/theme", () => ({
  useThemeStore: () => ({ options: [], selection: "system" }),
}));
vi.mock("@/api/client", () => ({
  fetchAgentdSettings: vi.fn(() => new Promise(() => {})),
  fetchProviderOAuthAccounts: vi.fn().mockResolvedValue([]),
  listSpecialistDefaults: vi.fn().mockResolvedValue({}),
}));
vi.mock("@/api/clientCore", () => ({
  apiClient: {
    get: async (path: string) => {
      expect(path).toBe("/settings/import");
      return { data: { available: false, imported: false } };
    },
  },
}));
vi.mock("@/api/secrets", () => ({
  listNamedSecrets: vi.fn().mockResolvedValue([]),
}));

const healthy = {
  state: "ok",
  path: "/private-marker/copy.db",
  sizeBytes: 2048,
  journalMode: "wal",
  tables: 37,
  migrations: 12,
  textSearch: true,
  vectors: true,
  startedAt: "2026-12-13T00:00:00Z",
  completedAt: "2026-12-13T00:00:01Z",
};
const button = (name: string) => screen.getByRole("button", { name });
async function openPanel() {
  render(SettingsView);
  await flushPromises();
  await fireEvent.click(button("Workspace & data"));
}
async function activate(name: string) {
  const control = button(name);
  control.focus();
  expect(control).toHaveFocus();
  await fireEvent.click(control);
  await flushPromises();
}

beforeEach(() => resetNative("desktop"));
afterEach(() => {
  cleanup();
  resetNative("web");
});

it("checks the active profile without settings or a provider and exports only on request", async () => {
  await openPanel();
  expect(StorageCheck.CheckProfile).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "Save Changes" })).toBeNull();
  expect(button("Save Report…")).toBeDisabled();
  StorageCheck.CheckProfile.mockResolvedValue(healthy);
  await activate("Check Storage");
  expect(StorageCheck.CheckProfile).toHaveBeenCalledWith();
  expect(document.body).toHaveTextContent("Active profile");
  expect(document.body).toHaveTextContent("37 tables");
  expect(document.body).toHaveTextContent("12 migrations");
  expect(document.body).toHaveTextContent("WAL");
  expect(document.body).toHaveTextContent(
    "Text search and vector search passed",
  );
  expect(document.body).not.toHaveTextContent("private-marker");
  expect(StorageCheck.SaveReport).not.toHaveBeenCalled();
  StorageCheck.SaveReport.mockResolvedValue("/private-marker/report.json");
  await activate("Save Report…");
  expect(StorageCheck.SaveReport).toHaveBeenCalledWith();
  expect(document.body).toHaveTextContent("Report saved");
  expect(document.body).not.toHaveTextContent("private-marker");
});

it.each([
  ["missing", "could not find"],
  ["locked", "Close"],
  ["incompatible", "Manifold database"],
  ["damaged", "Keep"],
  ["timeout", "timed out"],
  ["failed", "read permission"],
])(
  "offers recovery and a report for a %s copy without raw diagnostics",
  async (state, action) => {
    await openPanel();
    StorageCheck.CheckCopy.mockResolvedValue({
      state,
      detail: "private-marker",
      path: "private-marker",
    });
    await activate("Check a Copy…");
    expect(StorageCheck.CheckCopy).toHaveBeenCalledWith();
    expect(document.body).toHaveTextContent("Selected copy");
    expect(document.body).toHaveTextContent(action);
    expect(document.body).not.toHaveTextContent("private-marker");
    expect(button("Save Report…")).toBeEnabled();
  },
);

it("keeps the last report when a picker closes and permits retry after a save error", async () => {
  await openPanel();
  StorageCheck.CheckProfile.mockResolvedValue(healthy);
  await activate("Check Storage");
  StorageCheck.CheckCopy.mockResolvedValue(null);
  await activate("Check a Copy…");
  expect(document.body).toHaveTextContent("Active profile");
  StorageCheck.SaveReport.mockResolvedValueOnce("")
    .mockRejectedValueOnce(new Error("private-marker"))
    .mockResolvedValue("report.json");
  await activate("Save Report…");
  expect(document.body).not.toHaveTextContent("Report saved");
  await activate("Save Report…");
  expect(screen.getByRole("alert")).toHaveTextContent(".json");
  expect(document.body).not.toHaveTextContent("private-marker");
  await activate("Save Report…");
  expect(document.body).toHaveTextContent("Report saved");
  StorageCheck.CheckProfile.mockRejectedValueOnce(new Error("private-marker"));
  await activate("Check Storage");
  expect(screen.getByRole("alert")).toHaveTextContent("try again");
  expect(document.body).not.toHaveTextContent("private-marker");
  expect(button("Save Report…")).toBeDisabled();
  await activate("Check Storage");
  expect(button("Save Report…")).toBeEnabled();
});

it("prevents overlapping checks across section changes so export cannot save a stale result", async () => {
  await openPanel();
  let finish!: (value: typeof healthy) => void;
  const pending = new Promise<typeof healthy>((resolve) => {
    finish = resolve;
  });
  StorageCheck.CheckProfile.mockReturnValue(pending);
  await activate("Check Storage");
  expect(button("Check a Copy…")).toBeDisabled();
  await activate("General");
  await activate("Workspace & data");
  expect(button("Check Storage")).toBeDisabled();
  finish(healthy);
  await flushPromises();
  expect(button("Check Storage")).toBeEnabled();
  expect(button("Save Report…")).toBeDisabled();
});

it("omits the native action in the web fixture", async () => {
  resetNative("web");
  render(SettingsView);
  await flushPromises();
  expect(screen.queryByRole("button", { name: "Workspace & data" })).toBeNull();
});

const profile = {
  database: "/data/example.db",
  workdir: "/projects",
  freeBytes: 12345,
  lowSpace: false,
  pending: false,
  canRollback: false,
};
it("picks folders and previews recovery without sending any paths to the bridge", async () => {
  Backups.Status.mockResolvedValue(profile);
  await openPanel();
  await flushPromises();
  expect(screen.getByText(profile.database)).toBeVisible();
  Backups.Backup.mockResolvedValue(true);
  await activate("Back Up Database…");
  expect(Backups.Backup).toHaveBeenCalledWith();
  expect(document.body).toHaveTextContent("Backup saved");
  Backups.Restore.mockRejectedValueOnce(new Error("private-marker"))
    .mockResolvedValueOnce(false)
    .mockResolvedValue(true);
  await activate("Preview Restore…");
  expect(screen.getByRole("alert")).toHaveTextContent("original profile key");
  expect(document.body).not.toHaveTextContent("private-marker");
  await activate("Preview Restore…");
  expect(screen.queryByRole("alert")).toBeNull();
  Backups.Status.mockResolvedValue({
    ...profile,
    pending: true,
    canRollback: true,
  });
  await activate("Preview Restore…");
  expect(Backups.Restore).toHaveBeenCalledWith();
  expect(document.body).toHaveTextContent("Quit and reopen");
  Backups.Rollback.mockResolvedValue(true);
  await activate("Use Previous Database…");
  expect(Backups.Rollback).toHaveBeenCalledWith();
  Backups.ChooseWorkspace.mockResolvedValue(true);
  await activate("Choose Working Folder…");
  expect(Backups.ChooseWorkspace).toHaveBeenCalledWith();
});
it("warns when a backup would exhaust the profile drive", async () => {
  Backups.Status.mockResolvedValue({ ...profile, freeBytes: 0, lowSpace: true });
  await openPanel();
  await flushPromises();
  expect(button("Back Up Database…")).toBeDisabled();
  expect(document.body).toHaveTextContent("0.00 GiB available");
  expect(document.body).toHaveTextContent("Free up space");
  expect(button("Check Storage")).toBeEnabled();
});

it("keeps an unavailable reading separate from a full drive", async () => {
  Backups.Status.mockResolvedValue({ ...profile, freeBytes: 0, lowSpace: false });
  await openPanel();
  await flushPromises();
  expect(document.body).toHaveTextContent("Free space unknown");
  expect(button("Back Up Database…")).toBeEnabled();
});
