// Pure helpers for the chat page view model. No Vue, no store access.
import type { ChatMessage, ChatSessionMeta } from "@/types/chat";
import type { DropdownOption } from "@/types/dropdown";

/**
 * Changes whenever something visible in a message changes size, so the
 * transcript knows to keep following the bottom.
 */
export function chatMessageRenderSignature(message: ChatMessage) {
  const responseParts = (message.responseParts || []).map((part) => {
    if (part.type === "text") return `${part.id}:text:${part.content.length}`;
    if (part.type === "tool") {
      return `${part.id}:tool:${part.title}:${part.status}:${part.result?.length || 0}`;
    }
    return `${part.id}:input_request:${part.requestId}`;
  });
  const inputRequests = (message.inputRequests || []).map(
    (request) =>
      `${request.id}:${request.status}:${request.question}:${request.error || ""}:${request.answer || ""}:${(request.choiceIds || []).join(",")}`,
  );
  const attachments = (message.attachments || []).map(
    (attachment) =>
      `${attachment.id}:${attachment.kind}:${attachment.previewUrl || ""}`,
  );
  return [
    message.id,
    message.content.length,
    message.streaming ? 1 : 0,
    message.error || "",
    message.title || "",
    message.toolArgs?.length || 0,
    message.activityThoughtSummary?.length || 0,
    message.memoryContext?.text.length || 0,
    message.audioUrl || "",
    message.videoUrl || "",
    responseParts.join("|"),
    inputRequests.join("|"),
    attachments.join("|"),
  ].join(":");
}

/** Splits a stored "agent:model" label; a bare label is a model. */
export function parseAgentModelLabel(label?: string) {
  const raw = (label || "").trim();
  if (!raw) return { agentName: "", model: "" };
  const [maybeAgent, ...rest] = raw.split(":");
  if (rest.length) return { agentName: maybeAgent, model: rest.join(":") };
  return { agentName: "", model: raw };
}

/** A greeting name: the display name, else the local part of the email. */
export function usernameFromUser(
  user: { name?: string; email?: string } | null,
): string | null {
  const name = user?.name?.trim();
  if (name) return name;
  const email = user?.email?.trim();
  if (!email) return null;
  const at = email.indexOf("@");
  return at > 0 ? email.slice(0, at) : email;
}

/**
 * Project choices for a conversation. A project that is selected but no
 * longer listed is shown as a locked temporary entry so it is not silently
 * replaced.
 */
export function projectDropdownOptions(
  projects: Array<{ id: string; name: string }>,
  selectedProjectId: string,
): DropdownOption[] {
  const entries: DropdownOption[] = projects.map((p) => ({
    id: p.id,
    label: p.name,
    value: p.id,
  }));
  const temporarySelected = Boolean(
    selectedProjectId && !entries.some((p) => p.value === selectedProjectId),
  );
  if (temporarySelected) {
    entries.unshift({
      id: selectedProjectId,
      label: "Temporary project",
      value: selectedProjectId,
      disabled: true,
    });
  }
  if (!entries.length) {
    return [{ id: "", label: "Temporary project", value: "" }];
  }
  return [
    {
      id: "",
      label: "Use temporary project",
      value: "",
      disabled: temporarySelected,
    },
    ...entries,
  ];
}

/** The JSON document and file name for "Export conversation". */
export function chatExportDocument(
  session: Pick<
    ChatSessionMeta,
    "id" | "name" | "createdAt" | "updatedAt" | "model"
  >,
  messages: ChatMessage[],
  now = new Date(),
) {
  const payload = {
    exportedAt: now.toISOString(),
    session: {
      id: session.id,
      name: session.name,
      createdAt: session.createdAt,
      updatedAt: session.updatedAt,
      model: session.model,
    },
    messages: messages.map((msg) => ({
      id: msg.id,
      role: msg.role,
      content: msg.content,
      createdAt: msg.createdAt,
      agent: msg.agent,
      agentName: msg.agentName,
      agentModel: msg.agentModel,
      model: msg.model,
      title: msg.title,
      toolArgs: msg.toolArgs,
      attachments: msg.attachments?.map((att) => ({
        id: att.id,
        name: att.name,
        kind: att.kind,
        path: att.path,
      })),
    })),
  };
  const seen = new WeakSet();
  const json = JSON.stringify(
    payload,
    (_key, value) => {
      if (typeof value === "function" || typeof value === "symbol")
        return undefined;
      if (value && typeof value === "object") {
        if (seen.has(value)) return undefined;
        seen.add(value);
      }
      return value;
    },
    2,
  );
  const safeName = (session.name || "chat")
    .replace(/[^a-zA-Z0-9_-]/g, "_")
    .slice(0, 50);
  const stamp = now.toISOString().replace(/[:]/g, "-").slice(0, 19);
  return { json, filename: `${safeName}-${stamp}.json` };
}
