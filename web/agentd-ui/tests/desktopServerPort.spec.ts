import { render, waitFor } from "@testing-library/vue";
import { beforeEach, describe, expect, it, vi } from "vitest";

import DesktopServerPort from "@/components/DesktopServerPort.vue";
import { getDesktopRuntimeInfo } from "@/api/desktop";

vi.mock("@/api/desktop", () => ({
  getDesktopRuntimeInfo: vi.fn(),
}));

const getDesktopRuntimeInfoMock = vi.mocked(getDesktopRuntimeInfo);

describe("DesktopServerPort", () => {
  beforeEach(() => {
    getDesktopRuntimeInfoMock.mockReset();
  });

  it("displays the current backend address", async () => {
    getDesktopRuntimeInfoMock.mockResolvedValue({
      host: "127.0.0.1",
      port: "54321",
    });

    const view = render(DesktopServerPort);

    expect(
      await view.findByLabelText("Server address 127.0.0.1:54321"),
    ).toHaveTextContent("127.0.0.1:54321");
  });

  it("brackets IPv6 hosts in the displayed address", async () => {
    getDesktopRuntimeInfoMock.mockResolvedValue({
      host: "::1",
      port: "54321",
    });

    const view = render(DesktopServerPort);

    expect(
      await view.findByLabelText("Server address [::1]:54321"),
    ).toHaveTextContent("[::1]:54321");
  });

  it("stays hidden when runtime information is unavailable", async () => {
    getDesktopRuntimeInfoMock.mockRejectedValue(new Error("unavailable"));

    const view = render(DesktopServerPort);

    await waitFor(() => expect(getDesktopRuntimeInfoMock).toHaveBeenCalled());
    expect(view.container).toBeEmptyDOMElement();
  });
});
