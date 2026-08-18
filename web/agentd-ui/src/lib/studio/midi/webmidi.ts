import { decodeMidi } from "./message";
import { MidiSourceBase, type MidiInputSource, type MidiPort } from "./io";

/**
 * Hardware MIDI through the browser.
 *
 * Chromium only. WKWebView does not implement `requestMIDIAccess` — measured in
 * Phase 0 — so on the desktop app this source reports itself unavailable and the
 * native bridge takes over. Both back the same interface, so nothing downstream
 * knows which one is running.
 */

interface MIDIMessageLike {
  data: Uint8Array;
  timeStamp: number;
}

interface MIDIPortLike {
  id: string;
  name: string | null;
  state: string;
  onmidimessage?: ((event: MIDIMessageLike) => void) | null;
}

/**
 * The slice of `MIDIAccess` this source uses.
 *
 * Structural rather than the DOM's own `MIDIAccess`, so a test can hand over a
 * plain object instead of constructing a browser type it cannot instantiate.
 * `inputs` is a ReadonlyMap because that is what `MIDIInputMap` is — declaring
 * it as `Map` would make the real browser type fail to satisfy this.
 */
interface MIDIAccessLike {
  inputs: ReadonlyMap<string, MIDIPortLike>;
  onstatechange: ((event: unknown) => void) | null;
}

export interface WebMidiOptions {
  /** Injected in tests. Defaults to `navigator.requestMIDIAccess`. */
  request?: () => Promise<MIDIAccessLike>;
}

export class WebMidiSource extends MidiSourceBase implements MidiInputSource {
  readonly kind = "webmidi" as const;

  private access: MIDIAccessLike | null = null;
  private readonly request?: () => Promise<MIDIAccessLike>;

  constructor(options: WebMidiOptions = {}) {
    super();
    this.request = options.request;
  }

  async open(): Promise<boolean> {
    const request =
      this.request ??
      (
        navigator as Navigator & {
          requestMIDIAccess?: (options?: {
            sysex: boolean;
          }) => Promise<MIDIAccessLike>;
        }
      ).requestMIDIAccess?.bind(navigator);

    if (!request) return false;

    try {
      // No sysex: it needs a separate permission prompt and Studio does not
      // read a byte of it. Asking for what is not used is how a permission
      // dialog gets denied.
      this.access = (await request({ sysex: false })) as MIDIAccessLike;
    } catch {
      // Denied, or unavailable behind a permissions policy. Not an error worth
      // propagating — the caller's response is to use another source.
      return false;
    }

    // Re-checked after the await: `close()` can land while the permission
    // prompt is up, and assigning to a discarded access would leave a handler
    // firing into a source the caller believes is shut.
    const access = this.access;
    if (!access) return false;

    access.onstatechange = () => {
      this.refreshPorts();
      this.notifyPortsChanged();
    };
    this.refreshPorts();
    return true;
  }

  close(): void {
    if (this.access) {
      for (const port of this.access.inputs.values()) port.onmidimessage = null;
      this.access.onstatechange = null;
    }
    this.access = null;
    this.openPorts = [];
    this.clearListeners();
  }

  private refreshPorts(): void {
    if (!this.access) return;
    const ports: MidiPort[] = [];

    for (const port of this.access.inputs.values()) {
      ports.push({
        id: port.id,
        name: port.name ?? "MIDI input",
        connected: port.state === "connected",
      });

      // Re-attached on every refresh: hot-plugging replaces the port object, so
      // a handler bound once at open stops firing the moment a cable is pulled
      // and pushed back in.
      port.onmidimessage = (event: MIDIMessageLike) => {
        const message = decodeMidi(event.data);
        if (!message) return;
        this.emit({ message, time: event.timeStamp, portId: port.id });
      };
    }

    this.openPorts = ports;
  }
}
