import { MicrophonePermissions, isDesktop } from "@/lib/native";

/**
 * Opens a microphone stream. The desktop window needs the operating system's
 * permission before the web view may ask for the device.
 */
export async function openAuthorizedMicrophoneStream(
  constraints: MediaStreamConstraints,
  mediaDevices:
    | Pick<MediaDevices, "getUserMedia">
    | undefined = navigator.mediaDevices,
): Promise<MediaStream> {
  if (isDesktop() && !(await MicrophonePermissions.RequestAccess())) {
    throw new DOMException("Microphone access was denied.", "NotAllowedError");
  }
  if (!mediaDevices?.getUserMedia) {
    throw new Error("Microphone capture is unavailable.");
  }
  return mediaDevices.getUserMedia(constraints);
}
