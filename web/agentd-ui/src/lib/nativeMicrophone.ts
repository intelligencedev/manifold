import { MicrophonePermissions, isDesktop, onNativeEvent } from "@/lib/native";

/**
 * Opens a microphone stream. The desktop window needs the operating system's
 * permission before the web view may ask for the device.
 */
export async function openAuthorizedMicrophoneStream(
  constraints: MediaStreamConstraints,
  mediaDevices:
    | Pick<MediaDevices, "getUserMedia">
    | undefined = navigator.mediaDevices,
  current: () => boolean = () => true,
): Promise<MediaStream> {
  const check = (stream?: MediaStream) => {
    if (current() && !document.hidden) return;
    stream?.getTracks().forEach((track) => track.stop());
    throw new DOMException("Microphone capture cancelled.", "AbortError");
  };
  check();
  if (isDesktop() && !(await MicrophonePermissions.RequestAccess())) {
    throw new DOMException("Microphone access was denied.", "NotAllowedError");
  }
  check();
  if (!mediaDevices?.getUserMedia) {
    throw new Error("Microphone capture is unavailable.");
  }
  const stream = await mediaDevices.getUserMedia(constraints);
  check(stream);
  return stream;
}

/** A webview can stay visible to the DOM when its native window is hidden. */
export function watchMicrophoneVisibility(interrupt: () => void) {
  let hidden = false;
  const visibility = () => {
    if (document.hidden) interrupt();
  };
  const disconnect = isDesktop()
    ? onNativeEvent("manifold:window-visible", (visible) => {
        hidden = visible !== true;
        if (hidden) interrupt();
      })
    : undefined;
  document.addEventListener("visibilitychange", visibility);
  window.addEventListener("pagehide", interrupt);
  return {
    visible: () => !hidden && !document.hidden,
    dispose() {
      disconnect?.();
      document.removeEventListener("visibilitychange", visibility);
      window.removeEventListener("pagehide", interrupt);
    },
  };
}
