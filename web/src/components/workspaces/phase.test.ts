import { describe, expect, it } from 'vitest';
import type { Workspace } from '../../api/workspaces';
import { phaseInfo, problem, shortImage } from './phase';

const ws = (over: Partial<Workspace>): Workspace =>
  ({ phase: 'Running', deleting: false, conditions: [], ...over }) as Workspace;

describe('workspace phase', () => {
  it.each([
    [ws({}), 'Running', 'success'],
    [ws({ phase: 'Starting' }), 'Starting', 'info'],
    [ws({ phase: 'Failed' }), 'Failed', 'error'],
    [ws({ phase: 'Stopped' }), 'Stopped', 'grey'],
    [ws({ deleting: true }), 'Deleting', 'grey'],
  ])('%#: %s', (w, label, color) => {
    expect(phaseInfo(w)).toEqual({ label, color });
  });

  it('names the first unmet condition', () => {
    const w = ws({
      phase: 'Starting',
      conditions: [
        { type: 'VolumeReady', status: 'True' },
        { type: 'PodReady', status: 'False', reason: 'Starting', message: 'ErrImagePull' },
      ],
    });
    expect(problem(w)).toBe('ErrImagePull');
    expect(problem({ ...w, phase: 'Stopped' })).toBe('');
  });

  it.each([
    ['ghcr.io/org/devbox:1.2@sha256:abc', 'devbox:1.2'],
    ['devbox:1', 'devbox:1'],
  ])('%s → %s', (image, want) => {
    expect(shortImage(image)).toBe(want);
  });
});
