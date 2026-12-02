/** Serial browsing with one pending slot: rapid requests keep the newest target. */
export class TerminalBrowseQueue {
  private pending?: { version: number; action: () => Promise<void> };
  private version = 0;
  private runningVersion = 0;
  busy = false;

  get isLatest() { return this.runningVersion === this.version; }

  cancelPending() {
    this.pending = undefined;
    this.version++;
  }

  async run(action: () => Promise<void>): Promise<void> {
    this.pending = { version: ++this.version, action };
    if (this.busy) return;
    this.busy = true;
    try {
      while (this.pending) {
        const next = this.pending;
        this.pending = undefined;
        this.runningVersion = next.version;
        await next.action();
      }
    } finally {
      this.busy = false;
    }
  }
}
