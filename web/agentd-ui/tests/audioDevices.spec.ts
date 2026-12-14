import { mount, flushPromises } from "@vue/test-utils";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import AudioDevices from "@/components/settings/AudioDevices.vue";
import { loadRealtimeAudioSettings } from "@/lib/realtime/settings";
import { routeSpeech } from "@/lib/audioOutput";

const stop = vi.fn();
const close = vi.fn().mockResolvedValue(undefined);
const sink = vi.fn().mockResolvedValue(undefined);
const open = vi.fn();
const media = Object.assign(new EventTarget(), {
  enumerateDevices: vi.fn().mockResolvedValue([
    { kind: "audioinput", deviceId: "headset", label: "Headset" },
    { kind: "audiooutput", deviceId: "speakers", label: "Speakers" },
  ]),
  getUserMedia: open,
});
const stream = { getTracks: () => [{ stop }] };
class Context {
  setSinkId(id: string) {
    return sink(id);
  }
  close = close;
  async resume() {}
  createMediaStreamSource() {
    return { connect: vi.fn() };
  }
  createAnalyser() {
    return { fftSize: 32, getFloatTimeDomainData: vi.fn() };
  }
}
beforeEach(() => {
  vi.useFakeTimers();
  vi.clearAllMocks();
  vi.stubGlobal("AudioContext", Context);
  vi.stubGlobal("navigator", { mediaDevices: media });
  localStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});
it("uses selected devices, retries denial, and releases capture after five seconds", async () => {
  const panel = mount(AudioDevices);
  await flushPromises();
  const [mic, out] = panel.findAll("select");
  await mic!.setValue("headset");
  await out!.setValue("speakers");
  expect(loadRealtimeAudioSettings().inputDeviceId).toBe("headset");
  await routeSpeech(new Context() as unknown as AudioContext);
  expect(sink).toHaveBeenCalledWith("speakers");
  open
    .mockRejectedValueOnce(new DOMException("secret", "NotAllowedError"))
    .mockResolvedValueOnce(stream);
  const test = panel.get("button");
  await test.trigger("click");
  await flushPromises();
  expect(panel.text()).toContain("permission");
  expect(panel.text()).not.toContain("secret");
  await test.trigger("click");
  await flushPromises();
  expect(open).toHaveBeenLastCalledWith({
    audio: { deviceId: { exact: "headset" } },
  });
  await vi.advanceTimersByTimeAsync(5100);
  expect(stop).toHaveBeenCalledTimes(1);
  panel.unmount();
  expect(close).toHaveBeenCalledTimes(2);
});
it("disposes a late microphone after the panel closes", async () => {
  let deliver!: (value: typeof stream) => void;
  open.mockReturnValueOnce(
    new Promise((resolve) => {
      deliver = resolve;
    }),
  );
  const panel = mount(AudioDevices);
  await panel.get("button").trigger("click");
  await flushPromises();
  panel.unmount();
  deliver(stream);
  await flushPromises();
  expect(stop).toHaveBeenCalledOnce();
  expect(close).toHaveBeenCalledOnce();
});
it("stops when hardware changes and keeps a missing device explicit", async () => {
  const panel = mount(AudioDevices);
  await flushPromises();
  await panel.get("select").setValue("headset");
  open.mockResolvedValueOnce(stream);
  await panel.get("button").trigger("click");
  await flushPromises();
  media.enumerateDevices.mockResolvedValueOnce([]);
  media.dispatchEvent(new Event("devicechange"));
  await flushPromises();
  expect(panel.text()).toContain("Unavailable");
  expect(stop).toHaveBeenCalledOnce();
  panel.unmount();
});
