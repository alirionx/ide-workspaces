import { describe, expect, it } from 'vitest';
import { linkWarning, reposOfImage, suggestRepo } from './imagerepo';

const repos = [
  { name: 'devboxes', registry: 'ghcr.io/acme', pullCredentials: true },
  { name: 'public', registry: 'ghcr.io/acme', pullCredentials: false },
  { name: 'gitea', registry: 'gitea.example.com/team', pullCredentials: true },
];

describe('link of a template to an image repository (FP11-F-07)', () => {
  it('finds the repositories whose registry holds the image', () => {
    expect(reposOfImage('ghcr.io/ACME/python:1.0.0', repos).map((r) => r.name)).toEqual([
      'devboxes',
      'public',
    ]);
    expect(reposOfImage('ghcr.io/acme-other/python:1', repos)).toEqual([]);
    expect(
      reposOfImage('gitea.example.com/team/go:1@sha256:abc', repos).map((r) => r.name),
    ).toEqual(['gitea']);
  });

  it('suggests only an unambiguous repository', () => {
    expect(suggestRepo('gitea.example.com/team/go:1', repos)).toBe('gitea');
    expect(suggestRepo('ghcr.io/acme/python:1', repos)).toBe('');
    expect(suggestRepo('docker.io/library/debian', repos)).toBe('');
  });

  it('warns about a missing link to private images and a link to another registry', () => {
    expect(linkWarning('ghcr.io/acme/python:1', '', repos)).toContain(
      'registry of devboxes, which has pull credentials',
    );
    expect(linkWarning('docker.io/library/debian', '', repos)).toBe('');
    expect(linkWarning('ghcr.io/acme/python:1', 'devboxes', repos)).toBe('');
    expect(linkWarning('ghcr.io/acme/python:1', 'gitea', repos)).toContain(
      'not in the registry of gitea (gitea.example.com/team)',
    );
    expect(linkWarning('', '', repos)).toBe('');
    expect(linkWarning('ghcr.io/acme/python:1', '', [])).toBe('');
  });
});
