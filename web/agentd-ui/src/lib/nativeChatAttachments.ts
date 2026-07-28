interface NativeChatAttachmentPayload {
  name: string;
  size: number;
  mime: string;
  base64: string;
}

interface NativeChatAttachmentsBinding {
  SelectChatAttachments(): Promise<NativeChatAttachmentPayload[]>;
}

interface NativeChatAttachmentsWindow {
  go?: {
    desktop?: {
      ChatAttachments?: NativeChatAttachmentsBinding;
    };
  };
}

export function nativeChatAttachmentsBinding(
  candidate: NativeChatAttachmentsWindow = window as NativeChatAttachmentsWindow,
): NativeChatAttachmentsBinding | undefined {
  if (
    typeof document === "undefined" ||
    document.documentElement.dataset.host !== "desktop"
  ) {
    return undefined;
  }
  return candidate.go?.desktop?.ChatAttachments;
}

export async function selectNativeChatAttachmentFiles(
  candidate?: NativeChatAttachmentsWindow,
): Promise<File[] | null> {
  const binding = nativeChatAttachmentsBinding(candidate);
  if (!binding) return null;

  const attachments = await binding.SelectChatAttachments();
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
