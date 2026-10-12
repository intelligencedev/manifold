import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  advanceMassStudy,
  createMassStudy,
  fetchMassDefaults,
  fetchMassEvents,
  fetchMassExport,
  fetchMassStudy,
  listMassStudies,
} from "@/api/mass";
import { apiClient } from "@/api/client";

vi.mock("@/api/client", () => ({
  apiClient: {
    get: vi.fn(),
    post: vi.fn(),
  },
}));

const mockedApi = vi.mocked(apiClient);

describe("mass API client", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("fetches defaults with the reference config", async () => {
    mockedApi.get.mockResolvedValueOnce({
      data: { config: { search: { maxIterations: 15 } }, phases: ["plan"] },
    });

    await expect(fetchMassDefaults()).resolves.toEqual({
      config: { search: { maxIterations: 15 } },
      phases: ["plan"],
    });
    expect(mockedApi.get).toHaveBeenCalledWith("/mass/defaults");
  });

  it("lists studies from the envelope", async () => {
    mockedApi.get.mockResolvedValueOnce({
      data: { studies: [{ id: "s1" }] },
    });

    await expect(listMassStudies()).resolves.toEqual([{ id: "s1" }]);
    expect(mockedApi.get).toHaveBeenCalledWith("/mass/studies");
  });

  it("creates a study with model bindings", async () => {
    mockedApi.post.mockResolvedValueOnce({ data: { id: "s1" } });
    const req = {
      id: "s1",
      task: { id: "t1", prompt: "p" },
      models: { executor: { specialist: "gpt-sol" } },
    };

    await expect(createMassStudy(req)).resolves.toEqual({ id: "s1" });
    expect(mockedApi.post).toHaveBeenCalledWith("/mass/studies", req);
  });

  it("advances a phase with the phase query param", async () => {
    mockedApi.post.mockResolvedValueOnce({
      data: { phase: "search", status: "running" },
    });

    await expect(advanceMassStudy("s1", "search")).resolves.toEqual({
      phase: "search",
      status: "running",
    });
    expect(mockedApi.post).toHaveBeenCalledWith(
      "/mass/studies/s1/advance",
      null,
      { params: { phase: "search" } },
    );
  });

  it("fetches detail, export manifest, and events", async () => {
    mockedApi.get
      .mockResolvedValueOnce({ data: { study: { id: "s1" } } })
      .mockResolvedValueOnce({ data: { studyId: "s1", trainExamples: 15 } })
      .mockResolvedValueOnce({ data: { studyId: "s1", feedback: [] } });

    await expect(fetchMassStudy("s1")).resolves.toEqual({
      study: { id: "s1" },
    });
    await expect(fetchMassExport("s1")).resolves.toEqual({
      studyId: "s1",
      trainExamples: 15,
    });
    await expect(fetchMassEvents("s1")).resolves.toEqual({
      studyId: "s1",
      feedback: [],
    });

    expect(mockedApi.get).toHaveBeenNthCalledWith(1, "/mass/studies/s1");
    expect(mockedApi.get).toHaveBeenNthCalledWith(2, "/mass/studies/s1/export");
    expect(mockedApi.get).toHaveBeenNthCalledWith(3, "/mass/studies/s1/events");
  });
});
