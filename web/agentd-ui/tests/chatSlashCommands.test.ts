import { describe, expect, it } from "vitest";
import {
  listChatSlashCommands,
  resolveCompletedSlashCommand,
} from "@/utils/chatSlashCommands";

describe("listChatSlashCommands", () => {
  it("lists compact by default", () => {
    expect(listChatSlashCommands().map((c) => c.name)).toEqual(["compact"]);
  });

  it("filters by query", () => {
    expect(listChatSlashCommands("com").map((c) => c.name)).toEqual([
      "compact",
    ]);
    expect(listChatSlashCommands("zzz")).toEqual([]);
  });
});

describe("resolveCompletedSlashCommand", () => {
  it("resolves a bare /compact command", () => {
    expect(resolveCompletedSlashCommand("/compact")?.id).toBe("compact");
    expect(resolveCompletedSlashCommand("  /Compact  ")?.id).toBe("compact");
  });

  it("ignores normal prompts and incomplete tokens", () => {
    expect(resolveCompletedSlashCommand("hello")).toBeNull();
    expect(resolveCompletedSlashCommand("/comp")).toBeNull();
    expect(resolveCompletedSlashCommand("/compact now")).toBeNull();
  });
});
