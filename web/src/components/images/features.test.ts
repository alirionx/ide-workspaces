import { describe, expect, it } from 'vitest';
import { aboutOption, baseID, lookupID, majorOf, optionNames, withOption } from './features';

const version = { name: 'version', type: 'string', default: 'lts', values: ['lts', '22'] } as const;
const option = { ...version, values: [...version.values] };

describe('Features of an image and their catalog (FP-18)', () => {
  it.each([
    ['ghcr.io/devcontainers/features/node:2', 'ghcr.io/devcontainers/features/node', '2'],
    ['ghcr.io/devcontainers/features/node:1.6.3', 'ghcr.io/devcontainers/features/node', '1'],
    [' ghcr.io/Jane/Features/Node:latest ', 'ghcr.io/jane/features/node', ''],
    ['localhost:5000/jane/node', 'localhost:5000/jane/node', ''],
    ['localhost:5000/jane/node:3', 'localhost:5000/jane/node', '3'],
    ['ghcr.io/a/b/c@sha256:12ab', 'ghcr.io/a/b/c', ''],
  ])('reads ID and major version of %s (FP18-F-03, FP18-F-07)', (id, base, major) => {
    expect(baseID(id)).toBe(base);
    expect(majorOf(id)).toBe(major);
  });

  it('asks the catalog only for complete IDs', () => {
    expect(lookupID('ghcr.io/devcontainers/features/node:2')).toBe(
      'ghcr.io/devcontainers/features/node',
    );
    for (const id of ['', 'node', 'ghcr.io/', 'ghcr.io/devcontainers', 'ghcr.io/a/b/', './own']) {
      expect(lookupID(id)).toBe('');
    }
  });

  it('puts an option into the JSON and keeps what is there (FP18-F-06)', () => {
    expect(withOption('', option)).toBe('{"version":"lts"}');
    expect(withOption(' {"a": true} ', option)).toBe('{"a":true,"version":"lts"}');
    expect(withOption('{"version": "22"}', option)).toBe('{"version": "22"}');
    expect(withOption('{"a": ', option)).toBe('{"a": ');
    expect(withOption('[1]', option)).toBe('[1]');
    expect(optionNames('{"a": 1}')).toEqual(['a']);
    expect(optionNames('')).toEqual([]);
    expect(optionNames('{')).toBeNull();
  });

  it('describes an option', () => {
    expect(aboutOption({ ...option, description: 'Node.js version' })).toBe(
      'Node.js version. E.g.: lts, 22. Default: lts.',
    );
    expect(aboutOption({ name: 'x', type: 'boolean', default: false, description: 'Do it?' })).toBe(
      'Do it? Allowed: true or false. Default: false.',
    );
    expect(
      aboutOption({ name: 'x', type: 'string', default: '', values: ['a', 'b'], fixed: true }),
    ).toBe('Allowed: a, b. Default: none.');
  });
});
