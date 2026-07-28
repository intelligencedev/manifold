interface NativeMicrophonePermissionsBinding {
  RequestAccess(): Promise<boolean>;
}

interface NativeMicrophoneWindow {
  go?: {
    desktop?: {
      MicrophonePermissions?: NativeMicrophonePermissionsBinding;
    };
  };
}

export function nativeMicrophonePermissionsBinding(
  candidate: NativeMicrophoneWindow = window as NativeMicrophoneWindow,
): NativeMicrophonePermissionsBinding | undefined {
  if (
    typeof document === "undefined" ||
    document.documentElement.dataset.host !== "desktop"
  ) {
    return undefined;
  }
  return candidate.go?.desktop?.MicrophonePermissions;
}

export async function requestNativeMicrophoneAccess(
  candidate?: NativeMicrophoneWindow,
): Promise<boolean> {
  if (
    typeof document === "undefined" ||
    document.documentElement.dataset.host !== "desktop"
  ) {
    return true;
  }
  const binding = nativeMicrophonePermissionsBinding(candidate);
  if (!binding) {
    throw new Error("Native microphone controls are unavailable.");
  }
  return binding.RequestAccess();
}

export async function openAuthorizedMicrophoneStream(
  constraints: MediaStreamConstraints,
  options: {
    candidate?: NativeMicrophoneWindow;
    mediaDevices?: Pick<MediaDevices, "getUserMedia">;
  } = {},
): Promise<MediaStream> {
  if (!(await requestNativeMicrophoneAccess(options.candidate))) {
    throw new DOMException("Microphone access was denied.", "NotAllowedError");
  }
  const mediaDevices = options.mediaDevices ?? navigator.mediaDevices;
  if (!mediaDevices?.getUserMedia) {
    throw new Error("Microphone capture is unavailable.");
  }
  return mediaDevices.getUserMedia(constraints);
}
