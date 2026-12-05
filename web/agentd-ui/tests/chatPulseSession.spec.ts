import { render, screen } from "@testing-library/vue";
import { describe, expect, it, vi } from "vitest";
import ChatSessionPanel from "@/components/chat/ChatSessionPanel.vue";
import { sortChatSessions } from "@/stores/chatHelpers";
import type { ChatSessionMeta } from "@/types/chat";

const regular: ChatSessionMeta = {
  id: "regular",
  name: "Regular chat",
  kind: "chat",
  pinned: true,
  createdAt: "2026-11-14T12:00:00Z",
  updatedAt: "2026-11-14T12:00:00Z",
};
const pulse: ChatSessionMeta = {
  id: "pulse",
  name: "Pulse Agent",
  kind: "pulse",
  pinned: true,
  createdAt: "2026-11-13T12:00:00Z",
  updatedAt: "2026-11-13T12:00:00Z",
};

describe("reserved Pulse conversation", () => {
  it("always sorts ahead of newer pinned chats", () => {
    expect(sortChatSessions([regular, pulse]).map((session) => session.id)).toEqual([
      "pulse",
      "regular",
    ]);
  });

  it("offers chat selection without rename, unpin, or delete controls", () => {
    const { container } = render(ChatSessionPanel, {
      props: {
        model: {
          sessions: [regular, pulse],
          sessionsLoading: false,
          activeSessionId: pulse.id,
          activeSession: pulse,
          sessionDropdownOpen: false,
          checkedSessionCount: 0,
          allSessionsChecked: false,
          sessionIsStreaming: () => false,
          sessionAwaitingInput: () => false,
          messageCountFor: () => 0,
          sessionPinPending: () => false,
          selectSession: vi.fn(),
          toggleSessionDropdown: vi.fn(),
          createSession: vi.fn(),
          exportSession: vi.fn(),
          cockpitContextLabel: "0 tokens",
          cockpitContextPercent: 0,
        } as never,
      },
    });
    expect(
      [...container.querySelectorAll(".conversation-session-row strong")].map(
        (name) => name.textContent,
      ),
    ).toEqual(["Pulse Agent", "Regular chat"]);
    expect(screen.getByRole("button", { name: /Pulse Agent/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Delete conversation Pulse Agent" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Unpin conversation Pulse Agent" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Rename" })).toBeNull();
  });
});
