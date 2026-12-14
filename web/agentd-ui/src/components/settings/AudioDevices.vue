<script setup lang="ts">
import { onMounted, onScopeDispose, ref } from "vue";
import {
  openAuthorizedMicrophoneStream,
  watchMicrophoneVisibility,
} from "@/lib/nativeMicrophone";
import {
  loadRealtimeAudioSettings,
  saveRealtimeAudioSettings,
} from "@/lib/realtime/settings";
import {
  outputChoice,
  saveOutput,
  routeSpeech,
  supportsOutput,
} from "@/lib/audioOutput";

const input = ref(loadRealtimeAudioSettings().inputDeviceId);
const output = ref(outputChoice());
const devices = ref<MediaDeviceInfo[]>([]);
const active = ref<"input" | "output" | null>(null);
const level = ref(0);
const message = ref("");
const selectable = supportsOutput();
const media = navigator.mediaDevices;
let revision = 0;
let sequence = 0;
let stream: MediaStream | undefined;
let context: AudioContext | undefined;
let frame = 0;
let timer = 0;

async function refresh() {
  const id = ++revision;
  try {
    const list = await media?.enumerateDevices?.();
    if (revision === id) devices.value = (list ?? []).filter((d) => d.deviceId);
  } catch {
    if (revision === id) devices.value = [];
  }
}
function stop() {
  sequence++;
  window.clearTimeout(timer);
  cancelAnimationFrame(frame);
  stream?.getTracks().forEach((track) => track.stop());
  stream = undefined;
  void context?.close().catch(() => undefined);
  context = undefined;
  active.value = null;
  level.value = 0;
}
const visibility = watchMicrophoneVisibility(stop);
function changed() {
  stop();
  void refresh();
}
onMounted(() => {
  void refresh();
  media?.addEventListener?.("devicechange", changed);
});
onScopeDispose(() => {
  revision++;
  visibility.dispose();
  media?.removeEventListener?.("devicechange", changed);
  stop();
});
function save(kind: "input" | "output") {
  stop();
  try {
    if (kind === "input")
      saveRealtimeAudioSettings({
        ...loadRealtimeAudioSettings(),
        inputDeviceId: input.value,
      });
    else saveOutput(output.value);
    message.value = "Saved for the next recording or playback.";
  } catch {
    input.value = loadRealtimeAudioSettings().inputDeviceId;
    output.value = outputChoice();
    message.value = "Could not save the device selection.";
  }
}

async function test(kind: "input" | "output") {
  const same = active.value === kind;
  stop();
  message.value = "";
  if (same || !visibility.visible()) return;
  const id = sequence;
  const current = () => id === sequence && visibility.visible();
  active.value = kind;
  try {
    const ctx = (context = new AudioContext());
    await ctx.resume();
    if (!current()) return;
    if (kind === "output") {
      await routeSpeech(ctx);
      if (!current()) return;
      const tone = ctx.createOscillator();
      const volume = ctx.createGain();
      const start = ctx.currentTime;
      volume.gain.setValueAtTime(0, start);
      volume.gain.linearRampToValueAtTime(0.06, start + 0.04);
      volume.gain.linearRampToValueAtTime(0, start + 0.55);
      tone.connect(volume).connect(ctx.destination);
      tone.start(start);
      tone.stop(start + 0.55);
      timer = window.setTimeout(stop, 650);
      return;
    }
    const source = await openAuthorizedMicrophoneStream(
      { audio: input.value ? { deviceId: { exact: input.value } } : true },
      media,
      current,
    );
    if (!current()) {
      source.getTracks().forEach((track) => track.stop());
      return;
    }
    stream = source;
    void refresh();
    const analyser = ctx.createAnalyser();
    ctx.createMediaStreamSource(source).connect(analyser);
    const samples = new Float32Array(analyser.fftSize);
    function measure() {
      if (!current()) return;
      analyser.getFloatTimeDomainData(samples);
      let peak = 0;
      for (const sample of samples) peak = Math.max(peak, Math.abs(sample));
      level.value = peak;
      frame = requestAnimationFrame(measure);
    }
    measure();
    timer = window.setTimeout(stop, 5000);
  } catch {
    if (!current()) return;
    stop();
    message.value =
      kind === "input"
        ? "Check microphone permission in system privacy settings, select an available input and retry."
        : "Choose an available speaker or the system output and retry.";
  }
}
</script>

<template>
  <section
    class="space-y-3 rounded-lg border border-border p-4"
    aria-label="Audio devices"
  >
    <h3 class="text-sm font-semibold">Audio devices</h3>
    <p class="text-xs text-subtle-foreground">
      The five-second level check stays on this device. No audio is saved or
      sent.
    </p>
    <div class="grid gap-3 sm:grid-cols-2">
      <div class="space-y-2">
        <label class="block text-sm"
          >Microphone
          <select
            class="block w-full rounded border border-border bg-surface px-2 py-1.5"
            v-model="input"
            @change="save('input')"
          >
            <option value="">System input</option>
            <option
              v-if="input && !devices.some((d) => d.deviceId === input)"
              :value="input"
              disabled
            >
              Unavailable microphone
            </option>
            <option
              v-for="(mic, i) in devices.filter((d) => d.kind === 'audioinput')"
              :key="mic.deviceId"
              :value="mic.deviceId"
            >
              {{ mic.label || "Microphone " + (i + 1) }}
            </option>
          </select>
        </label>
        <button class="text-sm underline" type="button" @click="test('input')">
          {{ active === "input" ? "Stop check" : "Test microphone" }}
        </button>
        <meter
          v-if="active === 'input'"
          class="block w-full"
          aria-label="Microphone level"
          :value="level"
          min="0"
          max="1"
        />
      </div>
      <div class="space-y-2">
        <label class="block text-sm"
          >Speech output
          <select
            class="block w-full rounded border border-border bg-surface px-2 py-1.5"
            v-model="output"
            :disabled="!selectable"
            @change="save('output')"
          >
            <option value="">System output</option>
            <option
              v-if="output && !devices.some((d) => d.deviceId === output)"
              :value="output"
              disabled
            >
              Unavailable speaker
            </option>
            <option
              v-for="(speaker, i) in devices.filter(
                (d) => d.kind === 'audiooutput',
              )"
              :key="speaker.deviceId"
              :value="speaker.deviceId"
            >
              {{ speaker.label || "Speaker " + (i + 1) }}
            </option>
          </select>
        </label>
        <button class="text-sm underline" type="button" @click="test('output')">
          {{ active === "output" ? "Stop tone" : "Play test tone" }}
        </button>
        <p v-if="!selectable" class="text-xs">
          Choose the output in system sound settings.
        </p>
      </div>
    </div>
    <p role="status" class="text-xs">{{ message }}</p>
  </section>
</template>
