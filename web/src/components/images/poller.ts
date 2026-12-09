// BuildPoller refreshes the builds of images while one runs, and for a while after a save or
// rebuild until the provider reports the new run (FP11-F-05, ADR-0019: build status is external,
// so it is polled, and only then). It holds no Vue state; the page passes the results on.
import type { Builds } from '../../api/images';
import { pollInterval, shouldPoll } from './images';

export type FetchBuilds = (image: string) => Promise<Builds>;
export type OnBuilds = (image: string, builds: Builds) => void;

interface Watched {
  running: boolean;
  pendingSince?: number;
}

export class BuildPoller {
  private readonly watched = new Map<string, Watched>();
  private timer: ReturnType<typeof setTimeout> | undefined;
  private stopped = false;

  constructor(
    private readonly fetchBuilds: FetchBuilds,
    private readonly onBuilds: OnBuilds,
    private readonly now: () => number = Date.now,
  ) {}

  // track notes an image's state: running builds, or a save or rebuild that is about to start one.
  track(image: string, running: boolean, pending = false): void {
    const w = this.watched.get(image) ?? { running: false };
    w.running = running;
    if (pending) w.pendingSince = this.now();
    this.watched.set(image, w);
    this.schedule();
  }

  stop(): void {
    this.stopped = true;
    clearTimeout(this.timer);
    this.timer = undefined;
  }

  private active(): string[] {
    const now = this.now();
    return [...this.watched]
      .filter(([, w]) => shouldPoll(w.running, w.pendingSince, now))
      .map(([image]) => image);
  }

  private schedule(): void {
    if (this.stopped || this.timer !== undefined || this.active().length === 0) return;
    this.timer = setTimeout(() => void this.tick(), pollInterval);
  }

  private async tick(): Promise<void> {
    this.timer = undefined;
    for (const image of this.active()) {
      try {
        const builds = await this.fetchBuilds(image);
        if (this.stopped) return;
        const w = this.watched.get(image);
        if (w) {
          w.running = builds.running;
          // A new run showed up: from now on its state decides.
          if (builds.running) w.pendingSince = undefined;
        }
        this.onBuilds(image, builds);
      } catch {
        // A failed refresh is retried with the next tick.
      }
    }
    this.schedule();
  }
}
