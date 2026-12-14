import { ChatAttachments, isDesktop } from "@/lib/native";

/** Asks for files in the native picker. Null means use the browser's own. */
export async function selectNativeChatAttachmentFiles(): Promise<
  File[] | null
> {
  if (!isDesktop()) return null;

  const attachments = (await ChatAttachments.SelectChatAttachments()) ?? [];
  return attachments.map((attachment) => {
    const binary = atob(attachment.base64);
    const bytes = Uint8Array.from(binary, (character) =>
      character.charCodeAt(0),
    );
    return new File([bytes], attachment.name, {
      type: attachment.mime,
    });
  });
}
