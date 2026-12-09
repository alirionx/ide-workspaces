import { describe, expect, it } from 'vitest';
import {
  compareVersions,
  fromRows,
  imageNameRule,
  nextVersion,
  optionsError,
  pendingWindow,
  repoNameRule,
  shouldPoll,
  toRows,
  versionRule,
} from './images';

describe('image helpers (FP11-F-04, FP11-F-05)', () => {
  it.each([
    ['python', true],
    ['devbox.go_1-x', true],
    ['Python', false],
    ['-python', false],
    ['py--thon', false],
    ['a'.repeat(64), false],
  ])('image name %s valid: %s', (name, valid) => {
    expect(imageNameRule(name) === true).toBe(valid);
  });

  it.each([
    ['devboxes', true],
    ['a1-b', true],
    ['1abc', false],
    ['abc-', false],
    ['a'.repeat(41), false],
  ])('repository name %s valid: %s', (name, valid) => {
    expect(repoNameRule(name) === true).toBe(valid);
  });

  it('checks and orders versions', () => {
    expect(versionRule('1.2.3')).toBe(true);
    expect(versionRule('1.2')).not.toBe(true);
    expect(versionRule('01.2.3')).not.toBe(true);
    expect(compareVersions('1.10.0', '1.9.9')).toBeGreaterThan(0);
    expect(compareVersions('1.0.0', '1.0.0')).toBe(0);
    expect(compareVersions('bad', '0.0.1')).toBeLessThan(0);
    expect(nextVersion('1.2.3')).toBe('1.2.4');
    expect(nextVersion('')).toBe('1.0.0');
  });

  it('edits Feature options as JSON objects', () => {
    const rows = toRows([
      { id: 'ghcr.io/devcontainers/features/node:1', options: { version: '22' } },
      { id: 'ghcr.io/devcontainers/features/go:1', options: {} },
    ]);
    expect(rows).toEqual([
      { id: 'ghcr.io/devcontainers/features/node:1', options: '{"version":"22"}' },
      { id: 'ghcr.io/devcontainers/features/go:1', options: '' },
    ]);
    expect(optionsError('')).toBe('');
    expect(optionsError('{"a": 1}')).toBe('');
    expect(optionsError('[1]')).not.toBe('');
    expect(optionsError('{oops')).not.toBe('');
    expect(fromRows([...rows, { id: ' ', options: '' }])).toEqual([
      { id: 'ghcr.io/devcontainers/features/node:1', options: { version: '22' } },
      { id: 'ghcr.io/devcontainers/features/go:1', options: {} },
    ]);
  });

  it('polls while a build runs and for a while after a save', () => {
    expect(shouldPoll(true, undefined, 0)).toBe(true);
    expect(shouldPoll(false, undefined, 0)).toBe(false);
    expect(shouldPoll(false, 1000, 1000 + pendingWindow - 1)).toBe(true);
    expect(shouldPoll(false, 1000, 1000 + pendingWindow)).toBe(false);
  });
});
