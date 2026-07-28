import { afterEach, describe, expect, it, vi } from "vitest";

import {
  nativeChatAttachmentsBinding,
  selectNativeChatAttachmentFiles,
} from "@/lib/nativeChatAttachments";

describe("native chat attachments", () => {
  afterEach(() => {
    delete document.documentElement.dataset.host;
  });

  it("leaves the browser file picker untouched", async () => {
    document.documentElement.dataset.host = "web";
    const binding = { SelectChatAttachments: vi.fn() };
    const candidate = { go: { desktop: { ChatAttachments: binding } } };

    expect(nativeChatAttachmentsBinding(candidate)).toBeUndefined();
    await expect(
      selectNativeChatAttachmentFiles(candidate),
    ).resolves.toBeNull();
    expect(binding.SelectChatAttachments).not.toHaveBeenCalled();
  });

  it("converts native payloads into browser File objects", async () => {
    document.documentElement.dataset.host = "desktop";
    const binding = {
      SelectChatAttachments: vi.fn().mockResolvedValue([
        {
          name: "notes.md",
          size: 12,
          mime: "text/markdown",
          base64: btoa("hello native"),
        },
      ]),
    };
    const candidate = { go: { desktop: { ChatAttachments: binding } } };

    const files = await selectNativeChatAttachmentFiles(candidate);
    expect(files).toHaveLength(1);
    expect(files?.[0].name).toBe("notes.md");
    expect(files?.[0].type).toBe("text/markdown");
    const contents = await new Promise<string>((resolve) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result));
      reader.readAsText(files?.[0] as File);
    });
    expect(contents).toBe("hello native");
  });

  it("preserves native picker cancellation as an empty selection", async () => {
    document.documentElement.dataset.host = "desktop";
    const binding = {
      SelectChatAttachments: vi.fn().mockResolvedValue([]),
    };
    const candidate = { go: { desktop: { ChatAttachments: binding } } };

    await expect(selectNativeChatAttachmentFiles(candidate)).resolves.toEqual(
      [],
    );
  });
});
