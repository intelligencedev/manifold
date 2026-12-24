import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  sanitizeArtifactFilename,
  saveTextFile,
} from "@/lib/desktopSaveFile";
import ChatArtifactPane from "@/components/chat/ChatArtifactPane.vue";
import HtmlBlock from "@/components/chat/blocks/HtmlBlock.vue";
import BlockFrame from "@/components/chat/blocks/BlockFrame.vue";
import { ArtifactExports, resetNative } from "./support/native";

describe("sanitizeArtifactFilename", () => {
  it("normalizes filenames and preserves allowed artifact extensions", () => {
    expect(sanitizeArtifactFilename("pomodoro-timer.html")).toBe(
      "pomodoro-timer.html",
    );
    expect(sanitizeArtifactFilename("../dir/My Diagram!.svg")).toBe(
      "My-Diagram.svg",
    );
    expect(sanitizeArtifactFilename("flow.mmd")).toBe("flow.mmd");
    expect(sanitizeArtifactFilename("notes.exe")).toBe("notes.exe.html");
  });
});

describe("saveTextFile", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
  });

  afterEach(() => {
    vi.restoreAllMocks();
    resetNative("web");
  });

  it("uses native ArtifactExports.Save on desktop for success, cancel, and failure", async () => {
    resetNative("desktop");

    ArtifactExports.Save.mockResolvedValueOnce(true);
    await expect(
      saveTextFile({
        filename: "pomodoro.html",
        content: "<h1>Pomodoro</h1>",
        mimeType: "text/html;charset=utf-8",
      }),
    ).resolves.toBe("saved");
    expect(ArtifactExports.Save).toHaveBeenCalledWith(
      "pomodoro.html",
      "<h1>Pomodoro</h1>",
    );

    ArtifactExports.Save.mockResolvedValueOnce(false);
    await expect(
      saveTextFile({
        filename: "pomodoro.html",
        content: "<h1>Pomodoro</h1>",
        mimeType: "text/html;charset=utf-8",
      }),
    ).resolves.toBe("cancelled");

    ArtifactExports.Save.mockRejectedValueOnce(new Error("disk full"));
    await expect(
      saveTextFile({
        filename: "pomodoro.html",
        content: "<h1>Pomodoro</h1>",
        mimeType: "text/html;charset=utf-8",
      }),
    ).rejects.toThrow("disk full");
  });

  it("falls back to browser blob download when not on desktop", async () => {
    resetNative("web");
    const createUrl = vi
      .spyOn(URL, "createObjectURL")
      .mockReturnValue("blob:test-artifact");
    vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
    const clickSpy = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => {});

    const anchors: HTMLAnchorElement[] = [];
    const origCreate = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation(((
      tag: string,
      options?: ElementCreationOptions,
    ) => {
      const el = origCreate(tag, options);
      if (tag === "a") anchors.push(el as HTMLAnchorElement);
      return el;
    }) as typeof document.createElement);

    const outcome = await saveTextFile({
      filename: "diagram.svg",
      content: "<svg viewBox='0 0 10 10'></svg>",
      mimeType: "image/svg+xml;charset=utf-8",
    });

    expect(outcome).toBe("saved");
    expect(ArtifactExports.Save).not.toHaveBeenCalled();
    expect(createUrl).toHaveBeenCalledTimes(1);
    const blobArg = createUrl.mock.calls[0]?.[0] as Blob;
    expect(blobArg).toBeInstanceOf(Blob);
    expect(blobArg.type).toBe("image/svg+xml;charset=utf-8");
    const blobText = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result ?? ""));
      reader.onerror = () => reject(reader.error);
      reader.readAsText(blobArg);
    });
    expect(blobText).toBe("<svg viewBox='0 0 10 10'></svg>");
    expect(anchors[0]?.download).toBe("diagram.svg");
    expect(clickSpy).toHaveBeenCalledTimes(1);
  });
});

describe("rich-block and artifact Save UI feedback on desktop", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
    resetNative("desktop");
  });

  afterEach(() => {
    resetNative("web");
  });

  it("ChatArtifactPane handles success, cancel, and failure", async () => {
    const source = "<title>Pomodoro Timer</title><h1>Pomodoro</h1>";
    const wrapper = mount(ChatArtifactPane, {
      props: {
        artifact: { id: "a1", title: "Pomodoro Timer", source },
      },
    });
    const saveBtn = () =>
      wrapper.findAll("button").find((b) => /^Sav(e|ing…|ed)$/.test(b.text()))!;

    ArtifactExports.Save.mockResolvedValueOnce(true);
    await saveBtn().trigger("click");
    await flushPromises();
    expect(ArtifactExports.Save).toHaveBeenCalledWith(
      "pomodoro-timer.html",
      source,
    );
    expect(saveBtn().text()).toBe("Saved");
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);

    // Cancel keeps no error alert
    ArtifactExports.Save.mockResolvedValueOnce(false);
    await saveBtn().trigger("click");
    await flushPromises();
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);

    // Failure shows visible alert
    ArtifactExports.Save.mockRejectedValueOnce(new Error("permission denied"));
    await saveBtn().trigger("click");
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain("permission denied");
  });

  it("HtmlBlock interactive card handles success, cancel, and failure", async () => {
    const source = "<title>Pomodoro Card</title><div>App</div>";
    const wrapper = mount(HtmlBlock, {
      props: {
        source,
        closed: true,
        preview: true,
        interactive: true,
      },
    });
    const saveBtn = () =>
      wrapper.findAll("button").find((b) => /^Sav(e|ing…|ed)$/.test(b.text()))!;

    ArtifactExports.Save.mockResolvedValueOnce(true);
    await saveBtn().trigger("click");
    await flushPromises();
    expect(ArtifactExports.Save).toHaveBeenCalledWith(
      "pomodoro-card.html",
      source,
    );
    expect(saveBtn().text()).toBe("Saved");

    ArtifactExports.Save.mockResolvedValueOnce(false);
    await saveBtn().trigger("click");
    await flushPromises();
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);

    ArtifactExports.Save.mockRejectedValueOnce(new Error("save failed"));
    await saveBtn().trigger("click");
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain("save failed");
  });

  it("BlockFrame handles success, cancel, and failure for Mermaid/SVG/HTML blocks", async () => {
    const source = "flowchart LR\n  A --> B";
    const wrapper = mount(BlockFrame, {
      props: {
        label: "Mermaid diagram",
        source,
        filename: "diagram.mmd",
        mimeType: "text/plain;charset=utf-8",
        mode: "source",
      },
    });
    const saveBtn = () =>
      wrapper.findAll("button").find((b) => /^Sav(e|ing…|ed)$/.test(b.text()))!;

    ArtifactExports.Save.mockResolvedValueOnce(true);
    await saveBtn().trigger("click");
    await flushPromises();
    expect(ArtifactExports.Save).toHaveBeenCalledWith("diagram.mmd", source);
    expect(saveBtn().text()).toBe("Saved");

    ArtifactExports.Save.mockResolvedValueOnce(false);
    await saveBtn().trigger("click");
    await flushPromises();
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);

    ArtifactExports.Save.mockRejectedValueOnce(new Error("read-only folder"));
    await saveBtn().trigger("click");
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain("read-only folder");
  });
});
