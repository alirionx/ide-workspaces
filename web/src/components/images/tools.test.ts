import { describe, expect, it } from 'vitest';
import type { ListedTool, Tool } from '../../api/images';
import { fromToolRows, newRow, searchTools, toolErrors, toToolRows } from './tools';

const tool = (name: string, over: Partial<ListedTool> = {}): ListedTool => ({
  name,
  aliases: [],
  programs: [name],
  description: '',
  ...over,
});
const list = [
  tool('argocd'),
  tool('clusterctl', { description: 'Home for Cluster API, a subproject' }),
  tool('helm', { description: 'The Kubernetes package manager' }),
  tool('helmfile', { description: 'Deploy Helm charts' }),
  tool('kubectl', { aliases: ['k8s-cli'] }),
  tool('oc', { description: 'OpenShift client' }),
  tool('opentofu', { programs: ['tofu'] }),
  tool('vals', { description: 'Values for helm' }),
];
const names = (query: string) => searchTools(list, query).map((t) => t.name);
const sum = 'ab'.repeat(32);

describe('command-line tools of an image (FP19-F-01 to FP19-F-06)', () => {
  it('finds tools by name, alias, program and description, names first', () => {
    expect(names('cluster api')).toEqual(['clusterctl']);
    expect(names('TOFU')).toEqual(['opentofu']);
    expect(names('k8s-cli')).toEqual(['kubectl']);
    expect(names('helm')).toEqual(['helm', 'helmfile', 'vals']);
    expect(names('nothing')).toEqual([]);
    expect(names('')).toHaveLength(list.length);
  });

  it('turns tools into rows and back', () => {
    const tools: Tool[] = [
      { name: 'oc', version: '4.20' },
      { name: 'clusterctl' },
      { name: 'tkn', github: 'tektoncd/cli', version: '0.47.1' },
      { name: 'acme', url: 'https://example.org/acme', sha256: sum },
    ];
    const rows = toToolRows(tools);
    expect(rows.map((r) => r.kind)).toEqual(['list', 'list', 'github', 'url']);
    expect(fromToolRows([...rows, newRow('github')])).toEqual(tools);
    expect(fromToolRows([{ ...newRow('url', ' a '), url: ' u ', sha256: 'AB' }])).toEqual([
      { name: 'a', url: 'u', sha256: 'ab' },
    ]);
  });

  it('accepts valid rows and names what is wrong with others', () => {
    const row = (over: Partial<ReturnType<typeof newRow>>) => ({
      ...newRow('list', 'oc'),
      ...over,
    });
    const fields = (...rows: ReturnType<typeof newRow>[]) =>
      toolErrors(rows, list).map((e) => Object.keys(e));
    expect(
      fields(
        row({ version: '4.20' }),
        row({ kind: 'github', name: 'tkn', github: 'tektoncd/cli' }),
        row({ kind: 'url', name: 'acme', url: 'https://example.org/a?b=c', sha256: sum }),
        newRow('url'),
      ),
    ).toEqual([[], [], [], []]);
    expect(fields(row({}), row({}))).toEqual([[], ['name']]);
    expect(fields(row({ name: 'gone' }))).toEqual([['name']]);
    expect(toolErrors([row({ name: 'gone' })], null)).toEqual([{}]);
    expect(fields(row({ kind: 'github', name: 'docker', github: 'docker/cli' }))).toEqual([
      ['name'],
    ]);
    for (const version of ['{{ x }}', '$(id)', 'system', 'path:/x']) {
      expect(fields(row({ version }))).toEqual([['version']]);
    }
    expect(fields(row({ kind: 'github', name: 'a', github: 'https://github.com/a/b' }))).toEqual([
      ['github'],
    ]);
    expect(
      fields(
        row({ kind: 'github', name: 'a', github: 'x/y' }),
        row({ kind: 'github', name: 'b', github: 'X/Y' }),
      ),
    ).toEqual([[], ['github']]);
    expect(fields(row({ kind: 'url', name: 'a', url: 'http://x.org/a' }))).toEqual([
      ['url', 'sha256'],
    ]);
  });
});
