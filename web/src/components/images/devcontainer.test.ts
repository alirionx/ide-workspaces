import { describe, expect, it } from 'vitest';
import { imageName, importDevcontainer, maxImportSize, stripJsonc } from './devcontainer';

// A devcontainer.json as projects have it: comments, trailing commas, an image, a build,
// lifecycle commands and Features of every kind.
const sample = `// Project setup
{
  "name": "My Python App", /* shown in the editor */
  "image": "mcr.microsoft.com/devcontainers/python:3.13",
  "build": { "dockerfile": "Dockerfile", },
  "features": {
    "ghcr.io/devcontainers/features/node:1": { "version": "22", "nodeGypDependencies": true },
    "ghcr.io/devcontainers/features/go:1": "1.25",
    "ghcr.io/devcontainers/features/python:1": { "version": 3.13, "tools": ["uv"] },
    "./local-feature": {},
    "https://example.com/feature.tgz": {},
    "node": "lts",
  },
  "postCreateCommand": "pip install -r requirements.txt // not a comment",
  "forwardPorts": [8000],
  "remoteUser": "vscode",
}
`;

describe('devcontainer.json import (FP12-F-09)', () => {
  it('reads JSON with comments and trailing commas', () => {
    expect(JSON.parse(stripJsonc('{"a": "x // y /* z */", // c\n "b": [1, 2,], /* d */}'))).toEqual(
      { a: 'x // y /* z */', b: [1, 2] },
    );
    expect(JSON.parse(stripJsonc('{"a": "q\\" ,}"}'))).toEqual({ a: 'q" ,}' });
  });

  it('takes the name and the OCI Features, shows the image and lists the rest', () => {
    const r = importDevcontainer(sample);
    expect(r.name).toBe('my-python-app');
    expect(r.image).toBe('mcr.microsoft.com/devcontainers/python:3.13');
    expect(r.features).toEqual([
      {
        id: 'ghcr.io/devcontainers/features/node:1',
        options: '{"version":"22","nodeGypDependencies":true}',
      },
      { id: 'ghcr.io/devcontainers/features/go:1', options: '{"version":"1.25"}' },
      { id: 'ghcr.io/devcontainers/features/python:1', options: '{"version":"3.13"}' },
    ]);
    const skipped = Object.fromEntries(r.skipped.map((s) => [s.key, s.reason]));
    expect(Object.keys(skipped)).toEqual([
      'build',
      'features: ghcr.io/devcontainers/features/python:1: tools',
      'features: ./local-feature',
      'features: https://example.com/feature.tgz',
      'features: node',
      'postCreateCommand',
      'forwardPorts',
      'remoteUser',
    ]);
    expect(skipped.build).toContain('Dockerfile');
    expect(skipped['features: ./local-feature']).toContain('Local Features');
    expect(skipped['features: https://example.com/feature.tgz']).toContain('Tarball');
    expect(skipped['features: node']).toContain('legacy');
    expect(skipped.postCreateCommand).toContain('Lifecycle');
  });

  it('takes extensions and settings and lists other customizations (FP16-F-03)', () => {
    const r = importDevcontainer(`{"customizations": {
      "vscode": {
        "extensions": ["redhat.vscode-yaml", "a.b@1.2.3", "redhat.vscode-yaml", "-x.y", 1],
        "settings": {"editor.tabSize": 2},
        "mcp": {}
      },
      "codespaces": {}
    }}`);
    expect(r.extensions).toEqual(['redhat.vscode-yaml', 'a.b@1.2.3']);
    expect(r.settings).toEqual({ 'editor.tabSize': 2 });
    expect(r.skipped.map((s) => s.key)).toEqual([
      'customizations: vscode: extensions: -x.y',
      'customizations: vscode: extensions: 1',
      'customizations: vscode: mcp',
      'customizations: codespaces',
    ]);
  });

  it('takes the command-line tools of ide-workspaces (FP19-F-07)', () => {
    const r = importDevcontainer(`{"customizations": {"ide-workspaces": {
      "version": "1.2.0",
      "tools": [{"name": "oc", "version": "4.20"}, "helm", {"name": "x", "os": "linux"}]
    }}}`);
    expect(r.tools).toEqual([{ name: 'oc', version: '4.20' }]);
    expect(r.skipped.map((s) => s.key)).toEqual([
      'customizations: ide-workspaces: version',
      'customizations: ide-workspaces: tools: "helm"',
      'customizations: ide-workspaces: tools: {"name":"x","os":"linux"}',
    ]);
  });

  it('lists unknown keys and works without name and features', () => {
    const r = importDevcontainer('{"hostRequirements": {}, "something": 1}');
    expect(r).toEqual({
      name: '',
      features: [],
      extensions: [],
      settings: {},
      tools: [],
      image: '',
      skipped: [
        { key: 'hostRequirements', reason: 'Resources come from the workspace template.' },
        { key: 'something', reason: 'Not used by ide-workspaces.' },
      ],
    });
  });

  it.each([
    ['Python', 'python'],
    ['  Go & Node -- 2  ', 'go-node-2'],
    ['__x..y__', 'x.y'],
    ['!!!', ''],
    ['a'.repeat(70), 'a'.repeat(63)],
  ])('adjusts the name %s to %s', (input, want) => {
    expect(imageName(input)).toBe(want);
  });

  it.each([
    ['{oops', 'no valid devcontainer.json'],
    ['[1]', 'JSON object'],
    [' '.repeat(maxImportSize + 1), 'larger than'],
  ])('refuses %#', (text, message) => {
    expect(() => importDevcontainer(text)).toThrow(message);
  });
});
