import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Builds } from '../../api/images';
import { pendingWindow, pollInterval } from './images';
import { BuildPoller } from './poller';

const running: Builds = {
  running: true,
  builds: [
    { id: 1, number: 1, state: 'running', event: 'push', title: 't', commit: 'c', url: 'u' },
  ],
};
const done: Builds = { running: false, builds: [{ ...running.builds[0]!, state: 'succeeded' }] };

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe('BuildPoller (FP11-F-05)', () => {
  it('polls a running build until it is done', async () => {
    const fetchBuilds = vi.fn().mockResolvedValueOnce(running).mockResolvedValue(done);
    const onBuilds = vi.fn();
    const poller = new BuildPoller(fetchBuilds, onBuilds);
    poller.track('python', true);

    await vi.advanceTimersByTimeAsync(pollInterval);
    expect(onBuilds).toHaveBeenLastCalledWith('python', running);
    await vi.advanceTimersByTimeAsync(pollInterval);
    expect(onBuilds).toHaveBeenLastCalledWith('python', done);
    await vi.advanceTimersByTimeAsync(5 * pollInterval);
    expect(fetchBuilds).toHaveBeenCalledTimes(2);
  });

  it('does not poll images without running builds', async () => {
    const fetchBuilds = vi.fn();
    new BuildPoller(fetchBuilds, vi.fn()).track('python', false);
    await vi.advanceTimersByTimeAsync(5 * pollInterval);
    expect(fetchBuilds).not.toHaveBeenCalled();
  });

  it('waits for the run of a save, but not forever', async () => {
    const fetchBuilds = vi.fn().mockResolvedValue(done);
    const poller = new BuildPoller(fetchBuilds, vi.fn());
    poller.track('python', false, true);
    await vi.advanceTimersByTimeAsync(pendingWindow + 2 * pollInterval);
    const calls = fetchBuilds.mock.calls.length;
    // Ticks at 10 s, 20 s, … while the window is open.
    expect(calls).toBe(pendingWindow / pollInterval - 1);
    await vi.advanceTimersByTimeAsync(5 * pollInterval);
    expect(fetchBuilds).toHaveBeenCalledTimes(calls);
  });

  it('stops for good', async () => {
    const fetchBuilds = vi.fn().mockResolvedValue(running);
    const poller = new BuildPoller(fetchBuilds, vi.fn());
    poller.track('python', true);
    poller.stop();
    poller.track('go', true);
    await vi.advanceTimersByTimeAsync(3 * pollInterval);
    expect(fetchBuilds).not.toHaveBeenCalled();
  });
});
