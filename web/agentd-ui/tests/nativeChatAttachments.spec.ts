import { beforeEach, describe, expect, it, vi } from "vitest";

import { selectNativeChatAttachmentFiles } from "@/lib/nativeChatAttachments";
import { ChatAttachments, resetNative } from "./support/native";

beforeEach(() => resetNative("desktop"));

describe("native chat attachments", () => {
  it("leaves the browser file picker untouched", async () => {
    resetNative("web");

    await expect(selectNativeChatAttachmentFiles()).resolves.toBeNull();
    expect(ChatAttachments.SelectChatAttachments).not.toHaveBeenCalled();
  });

  it("converts native payloads into browser File objects", async () => {
    ChatAttachments.SelectChatAttachments.mockResolvedValue([
      {
        name: "notes.md",
        size: 12,
        mime: "text/markdown",
        base64: btoa("hello native"),
      },
    ]);

    const files = await selectNativeChatAttachmentFiles();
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

  it.each([[[]], [null]])(
    "treats a cancelled native picker (%j) as an empty selection",
    async (selection) => {
      ChatAttachments.SelectChatAttachments.mockResolvedValue(selection);

      await expect(selectNativeChatAttachmentFiles()).resolves.toEqual([]);
    },
  );
});
