// Rules and helpers for the command-line tools of an image (FP19-F-01 to FP19-F-06), kept free of
// Vue so they are easy to test.
import type { ListedTool, Tool } from '../../api/images';

// The backend's limits and patterns (imagedef).
export const maxTools = 50;
const maxHits = 50;
const nameRE = /^[a-z0-9][a-z0-9._-]{0,62}$/;
const versionRE = /^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$/;
const githubRE = /^[A-Za-z0-9][A-Za-z0-9-]{0,38}\/[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}$/;
const urlRE =
  /^https:\/\/[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]{1,5})?\/[A-Za-z0-9._~/%+=&?@:,-]{1,1000}$/;
const sha256RE = /^[a-f0-9]{64}$/;
const platform = ['ide-entrypoint', 'docker', 'code-server', 'tini'];

// A tool as the form edits it: from the list, from GitHub releases or from a URL.
export interface ToolRow {
  kind: 'list' | 'github' | 'url';
  name: string;
  version: string;
  github: string;
  url: string;
  sha256: string;
}

export type ToolErrors = Partial<Record<'name' | 'version' | 'github' | 'url' | 'sha256', string>>;

export function newRow(kind: ToolRow['kind'], name = ''): ToolRow {
  return { kind, name, version: '', github: '', url: '', sha256: '' };
}

export function toToolRows(tools: Tool[]): ToolRow[] {
  return tools.map((t) => ({ ...newRow(t.url ? 'url' : t.github ? 'github' : 'list'), ...t }));
}

const isEmpty = (r: ToolRow) =>
  [r.name, r.version, r.github, r.url, r.sha256].every((v) => v.trim() === '');

// fromToolRows returns the tools to save, without empty rows and empty fields.
export function fromToolRows(rows: ToolRow[]): Tool[] {
  return rows
    .filter((r) => !isEmpty(r))
    .map((r) => {
      const tool: Tool = { name: r.name.trim() };
      if (r.kind !== 'url' && r.version.trim()) tool.version = r.version.trim();
      if (r.kind === 'github') tool.github = r.github.trim();
      if (r.kind === 'url') {
        tool.url = r.url.trim();
        tool.sha256 = r.sha256.trim().toLowerCase();
      }
      return tool;
    });
}

// toolErrors checks the rows, one object per row, empty when fine. Without the list (null), names
// are left to the server.
export function toolErrors(rows: ToolRow[], list: ListedTool[] | null): ToolErrors[] {
  const names = new Set<string>();
  const repos = new Set<string>();
  return rows.map((row) => {
    const errors: ToolErrors = {};
    if (isEmpty(row)) return errors;
    const name = row.name.trim();
    if (!nameRE.test(name)) {
      errors.name =
        'The name of the program: lowercase letters, digits, dots, dashes, underscores.';
    } else if (platform.includes(name)) {
      errors.name = `${name} is a program of the workspace itself.`;
    } else if (names.has(name)) {
      errors.name = `${name} is listed twice.`;
    } else if (row.kind === 'list' && list && !list.some((t) => t.name === name)) {
      errors.name = 'Not in the list any more; remove it or use an own source.';
    }
    names.add(name);
    const version = row.version.trim();
    if (row.kind !== 'url' && version && (!versionRE.test(version) || version === 'system')) {
      errors.version = 'E.g. 4.20 or 4.20.3.';
    }
    if (row.kind === 'github') {
      const repo = row.github.trim().toLowerCase();
      if (!githubRE.test(repo)) errors.github = 'Use owner/repository, e.g. tektoncd/cli.';
      else if (repos.has(repo)) errors.github = `${repo} is listed twice.`;
      repos.add(repo);
    }
    if (row.kind === 'url') {
      if (!urlRE.test(row.url.trim())) {
        errors.url = 'An https:// address without credentials, spaces, quotes and braces.';
      }
      if (!sha256RE.test(row.sha256.trim().toLowerCase())) errors.sha256 = '64 hex digits.';
    }
    return errors;
  });
}

// searchTools finds the tools that have all words in name, aliases, programs or description; the
// best matches of the name come first.
export function searchTools(list: ListedTool[], query: string): ListedTool[] {
  const text = query.trim().toLowerCase();
  const words = text.split(/\s+/).filter((w) => w !== '');
  const rank = (t: ListedTool): number => {
    const others = [...t.aliases, ...t.programs].map((s) => s.toLowerCase());
    if (t.name === text) return 0;
    if (others.includes(text)) return 1;
    if (t.name.startsWith(text)) return 2;
    if (words.every((w) => t.name.includes(w))) return 3;
    if (words.every((w) => [t.name, ...others].some((s) => s.includes(w)))) return 4;
    const all = [t.name, ...others, t.description.toLowerCase()].join(' ');
    return words.every((w) => all.includes(w)) ? 5 : -1;
  };
  return list
    .map((tool) => ({ tool, rank: rank(tool) }))
    .filter((h) => h.rank >= 0)
    .sort((a, b) => a.rank - b.rank || a.tool.name.localeCompare(b.tool.name))
    .slice(0, maxHits)
    .map((h) => h.tool);
}
