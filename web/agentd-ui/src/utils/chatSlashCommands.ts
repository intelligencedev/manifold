export type ChatSlashCommandId = "compact";

export interface ChatSlashCommand {
  id: ChatSlashCommandId;
  name: string;
  description: string;
}

export const CHAT_SLASH_COMMANDS: ChatSlashCommand[] = [
  {
    id: "compact",
    name: "compact",
    description:
      "Compact conversation memory (native Responses compaction + plain summary when supported)",
  },
];

export function listChatSlashCommands(query = ""): ChatSlashCommand[] {
  const q = (query || "").trim().toLowerCase();
  if (!q) return CHAT_SLASH_COMMANDS;
  return CHAT_SLASH_COMMANDS.filter(
    (command) =>
      command.name.toLowerCase().includes(q) ||
      command.description.toLowerCase().includes(q),
  );
}

/**
 * Resolve a full draft line as a completed slash command (no trailing args yet).
 * Returns null when the text is normal chat content.
 */
export function resolveCompletedSlashCommand(
  text: string,
): ChatSlashCommand | null {
  const input = (text || "").trim();
  if (!input.startsWith("/")) return null;
  const token = input.slice(1).trim();
  if (!token || /\s/.test(token)) return null;
  return (
    CHAT_SLASH_COMMANDS.find(
      (command) => command.name.toLowerCase() === token.toLowerCase(),
    ) || null
  );
}
