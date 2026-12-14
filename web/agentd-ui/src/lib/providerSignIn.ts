import { Browser, isDesktop } from "@/lib/native";

/** Opens a model provider's sign-in page in the default browser. */
export async function openProviderSignIn(url: string): Promise<void> {
  if (isDesktop()) {
    await Browser.OpenExternalURL(url);
    return;
  }
  window.open(url, "_blank", "noopener");
}
