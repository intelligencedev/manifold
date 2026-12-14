import { connectDesktopCommands } from "@/lib/desktopCommands";
import { confirmWindowHide } from "./support/native";
import { effectScope, ref } from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { useChatVoiceRecording } from "@/composables/chat/chatVoiceRecording";
import {
  emitNative,
  MicrophonePermissions,
  nativeListeners,
  resetNative,
} from "./support/native";

const scope = () => {
  resetNative("desktop");
  const getUserMedia = vi.fn();
  const close = vi.fn();
  const stop = vi.fn();
  const stream = { getTracks: () => [{ stop }] };
  getUserMedia.mockResolvedValue(stream);
  MicrophonePermissions.RequestAccess.mockResolvedValue(true);
  vi.stubGlobal(
    "AudioContext",
    class {
      sampleRate = 48000;
      close = close;
      createMediaStreamSource() {
        return { connect: vi.fn(), disconnect: vi.fn() };
      }
      createScriptProcessor() {
        return { connect: vi.fn(), disconnect: vi.fn() };
      }
    },
  );
  vi.stubGlobal("navigator", { mediaDevices: { getUserMedia } });
  const owner = effectScope();
  const voice = owner.run(() =>
    useChatVoiceRecording({ draft: ref(""), autoSizeComposer: vi.fn() }),
  )!;
  return { owner, voice, stream, stop, close, getUserMedia };
};

afterEach(() => vi.unstubAllGlobals());

const visibility = "manifold:window-visible";

it("discards a hidden recording without transcribing and requires an explicit restart", async () => {
  const { owner, voice, stop, close, getUserMedia } = scope();
  const upload = vi.fn();
  vi.stubGlobal("fetch", upload);
  await Promise.all([voice.startRecording(), voice.startRecording()]);
  expect(voice.isRecording.value).toBe(true);
  emitNative(visibility, false);
  expect(voice.isRecording.value).toBe(false);
  expect(stop).toHaveBeenCalledOnce();
  expect(close).toHaveBeenCalledOnce();
  await voice.startRecording();
  emitNative(visibility, true);
  expect(getUserMedia).toHaveBeenCalledOnce();
  expect(upload).not.toHaveBeenCalled();
  await voice.startRecording();
  owner.stop();
  expect(stop).toHaveBeenCalledTimes(2);
  expect(nativeListeners(visibility)).toBe(0);
});

it("does not reach the device if interrupted during permission", async () => {
  const { owner, voice, getUserMedia } = scope();
  const pending = voice.startRecording();
  window.dispatchEvent(new Event("pagehide"));
  await pending;
  expect(getUserMedia).not.toHaveBeenCalled();
  owner.stop();
});

it("closes a late device without touching a newer recording", async () => {
  const { owner, voice, stop, getUserMedia } = scope();
  let resolve!: (stream: unknown) => void;
  const oldStop = vi.fn();
  getUserMedia.mockReturnValueOnce(
    new Promise((ready) => {
      resolve = ready;
    }),
  );
  const pending = voice.startRecording();
  await vi.waitFor(() => expect(getUserMedia).toHaveBeenCalledOnce());
  emitNative(visibility, false);
  emitNative(visibility, true);
  await voice.startRecording();
  resolve({ getTracks: () => [{ stop: oldStop }] });
  await pending;
  expect(oldStop).toHaveBeenCalledOnce();
  expect(stop).not.toHaveBeenCalled();
  expect(voice.isRecording.value).toBe(true);
  owner.stop();
  expect(stop).toHaveBeenCalledOnce();
});

it("explains native denial without requesting a device", async () => {
  const { owner, voice, getUserMedia } = scope();
  MicrophonePermissions.RequestAccess.mockResolvedValue(false);
  await voice.startRecording();
  expect(voice.lastError.value).toMatch(/permission denied/);
  expect(getUserMedia).not.toHaveBeenCalled();
  owner.stop();
});

it("acknowledges native hide only after active tracks have stopped", async () => {
  const { voice, owner, stop } = scope();
  const disconnect = connectDesktopCommands({
    navigate: vi.fn(),
    toggleSidebar: vi.fn(),
    openCommandPalette: vi.fn(),
  });
  await voice.startRecording();
  confirmWindowHide.mockResolvedValue(false);
  emitNative(visibility, "hide-1");
  await Promise.resolve();
  expect(confirmWindowHide).toHaveBeenCalledWith("hide-1");
  expect(stop).toHaveBeenCalledBefore(confirmWindowHide);
  disconnect();
  owner.stop();
  expect(nativeListeners(visibility)).toBe(0);
});
