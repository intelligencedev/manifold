type Turn = (signal: AbortSignal) => Promise<void>;

// One upload in progress and at most two waiting utterances. A slow recognizer
// must not keep accumulating microphone data or delay a subsequent call.
export class TranscriptionQueue {
  private readonly turns: Turn[] = [];
  private current?: AbortController;

  constructor(private readonly onError: (error: unknown) => void) {}

  offer(turn: Turn): boolean {
    if (this.turns.length >= 3) return false;
    this.turns.push(turn);
    if (!this.current) {
      this.current = new AbortController();
      void this.drain(this.current.signal);
    }
    return true;
  }

  cancel() {
    const current = this.current;
    this.current = undefined;
    this.turns.length = 0;
    current?.abort();
  }

  private async drain(signal: AbortSignal) {
    while (this.turns.length) {
      try {
        await this.turns[0](signal);
      } catch (error) {
        if (!signal.aborted) this.onError(error);
      }
      if (signal.aborted) return;
      this.turns.shift();
    }
    this.current = undefined;
  }
}
