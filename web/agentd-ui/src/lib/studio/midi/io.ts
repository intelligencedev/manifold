import type { MidiMessage } from "./message";

/**
 * Where MIDI comes from, and where it goes.
 *
 * One interface over four very different things: a hardware port through Web
 * MIDI, a hardware port through the desktop's native bridge, the computer
 * keyboard, and an on-screen keyboard. Everything downstream — routing, learn,
 * the instruments — sees only this, which is what lets the whole path be tested
 * with a fake and lets the desktop bridge arrive later without the router
 * changing.
 */

export interface MidiPort {
  id: string;
  name: string;
  /** False when the port has gone away but is still listed. */
  connected: boolean;
}

/** A message and when it happened, in milliseconds on `performance.now`'s clock. */
export interface TimedMessage {
  message: MidiMessage;
  /**
   * When the message was generated, not when it was read.
   *
   * A hardware port timestamps at the driver; the gap between that and the main
   * thread noticing is tens of milliseconds under load, and playing every note
   * at read time makes a fast passage arrive in clumps.
   */
  time: number;
  /** Which port it came from, for per-port routing. */
  portId: string;
}

export type MidiListener = (event: TimedMessage) => void;

export interface MidiInputSource {
  readonly kind: "webmidi" | "desktop" | "qwerty" | "onscreen" | "fake";
  /** Ports this source offers. Empty for sources that are not hardware. */
  ports(): MidiPort[];
  /** Starts delivering. Resolves false when the source is unavailable. */
  open(): Promise<boolean>;
  close(): void;
  subscribe(listener: MidiListener): () => void;
  /** Fires when ports appear or disappear. */
  onPortsChanged(listener: () => void): () => void;
}

export interface MidiOutputSink {
  send(portId: string, message: MidiMessage): void;
  ports(): MidiPort[];
}

/**
 * Shared plumbing for a source: listeners, ports, and the change callback.
 *
 * Written once because all four backends need exactly this and none of them
 * needs anything more from a base class. Subclassing for behaviour would be
 * worse; sharing the bookkeeping is worth it.
 */
export class MidiSourceBase {
  private listeners = new Set<MidiListener>();
  private portListeners = new Set<() => void>();
  protected openPorts: MidiPort[] = [];

  ports(): MidiPort[] {
    return [...this.openPorts];
  }

  subscribe(listener: MidiListener): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  onPortsChanged(listener: () => void): () => void {
    this.portListeners.add(listener);
    return () => this.portListeners.delete(listener);
  }

  protected emit(event: TimedMessage): void {
    // Copied before iterating: a listener that unsubscribes itself on the first
    // note — which "learn" does by design — would otherwise mutate the set
    // mid-iteration.
    for (const listener of [...this.listeners]) listener(event);
  }

  protected notifyPortsChanged(): void {
    for (const listener of [...this.portListeners]) listener();
  }

  protected clearListeners(): void {
    this.listeners.clear();
    this.portListeners.clear();
  }
}

/** A source driven by tests, with no host API behind it. */
export class FakeMidiSource extends MidiSourceBase implements MidiInputSource {
  readonly kind = "fake" as const;
  private opened = false;

  constructor(
    ports: MidiPort[] = [{ id: "fake", name: "Fake", connected: true }],
  ) {
    super();
    this.openPorts = ports;
  }

  async open(): Promise<boolean> {
    this.opened = true;
    return true;
  }

  close(): void {
    this.opened = false;
    this.clearListeners();
  }

  get isOpen(): boolean {
    return this.opened;
  }

  /** Delivers a message as though hardware had sent it. */
  deliver(message: MidiMessage, time = 0, portId = "fake"): void {
    this.emit({ message, time, portId });
  }

  setPorts(ports: MidiPort[]): void {
    this.openPorts = ports;
    this.notifyPortsChanged();
  }
}
