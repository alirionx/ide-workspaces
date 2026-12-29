import type { Limits, LimitsInfo, Used } from '../../api/limits';
import type { DockerResources, Resources } from '../../api/workspaces';

// The arithmetic of the limits for display and early hints (FP9-F-12, FP9-F-13). The server decides.

const factors: Record<string, number> = {
  '': 1,
  m: 1e-3,
  k: 1e3,
  M: 1e6,
  G: 1e9,
  T: 1e12,
  P: 1e15,
  E: 1e18,
  Ki: 2 ** 10,
  Mi: 2 ** 20,
  Gi: 2 ** 30,
  Ti: 2 ** 40,
  Pi: 2 ** 50,
  Ei: 2 ** 60,
};

// parseQuantity reads a Kubernetes quantity, e.g. "500m" or "4Gi"; null when it is none.
export function parseQuantity(text: string): number | null {
  const m = /^([0-9]+(?:\.[0-9]+)?)([A-Za-z]*)$/.exec(text.trim());
  const factor = factors[m?.[2] ?? ''];
  return m && factor !== undefined ? Number(m[1]) * factor : null;
}

const round = (n: number) => String(Math.round(n * 100) / 100);

export function formatCpu(cores: number): string {
  return round(cores);
}

// formatBytes shows a size in the largest binary unit that keeps it at 1 or more.
export function formatBytes(bytes: number): string {
  for (const unit of ['Ti', 'Gi', 'Mi', 'Ki']) {
    const factor = factors[unit] ?? 1;
    if (bytes >= factor) return round(bytes / factor) + unit;
  }
  return bytes === 0 ? '0' : round(bytes);
}

export type Kind = 'workspaces' | 'cpu' | 'memory' | 'storage';

export type Amounts = Record<Kind, number>;

const kinds: Kind[] = ['workspaces', 'cpu', 'memory', 'storage'];

export const kindTitle: Record<Kind, string> = {
  workspaces: 'Workspaces',
  cpu: 'CPU',
  memory: 'Memory',
  storage: 'Storage',
};

function format(kind: Kind, n: number): string {
  if (kind === 'workspaces') return String(n);
  return kind === 'cpu' ? formatCpu(n) : formatBytes(n);
}

function amounts(u: Used): Amounts {
  return {
    workspaces: u.workspaces,
    cpu: parseQuantity(u.cpu) ?? 0,
    memory: parseQuantity(u.memory) ?? 0,
    storage: parseQuantity(u.storage) ?? 0,
  };
}

// limitOf returns a limit as a number, null when it is unlimited.
function limitOf(l: Limits, kind: Kind): number | null {
  const value = l[kind];
  if (value === undefined) return null;
  return typeof value === 'number' ? value : parseQuantity(value);
}

export interface UseRow {
  kind: Kind;
  title: string;
  used: string;
  // Unset when it is unlimited.
  limit?: string;
  percent: number;
  // The share of retained volumes, for the storage.
  retained?: string;
  // The limit was lowered below the use.
  over: boolean;
}

// useRows lists what is in use of each limit; all adds the unlimited ones.
export function useRows(info: LimitsInfo, all = false): UseRow[] {
  const used = amounts(info.used);
  const rows: UseRow[] = [];
  for (const kind of kinds) {
    const limit = limitOf(info.limits, kind);
    if (limit === null && !all) continue;
    const retained = kind === 'storage' ? (parseQuantity(info.retainedStorage) ?? 0) : 0;
    rows.push({
      kind,
      title: kindTitle[kind],
      used: format(kind, used[kind]),
      ...(limit === null ? {} : { limit: format(kind, limit) }),
      percent: limit === null ? 0 : limit > 0 ? (used[kind] / limit) * 100 : 100,
      ...(retained > 0 ? { retained: formatBytes(retained) } : {}),
      over: limit !== null && used[kind] > limit,
    });
  }
  return rows;
}

// podAmounts returns the CPU and memory a workspace needs while it runs, with its Docker sidecar.
export function podAmounts(
  r: Pick<Resources, 'cpu' | 'memory'>,
  docker?: DockerResources,
): Pick<Amounts, 'cpu' | 'memory'> {
  return {
    cpu: (parseQuantity(r.cpu) ?? 0) + (parseQuantity(docker?.cpu ?? '0') ?? 0),
    memory: (parseQuantity(r.memory) ?? 0) + (parseQuantity(docker?.memory ?? '0') ?? 0),
  };
}

const nothing: Amounts = { workspaces: 0, cpu: 0, memory: 0, storage: 0 };

// leftText lists what is left, e.g. "2 workspaces · 3 CPU · 6Gi memory"; own is what the changed
// workspace gives back. Empty without limits.
export function leftText(info: LimitsInfo, own: Partial<Amounts> = {}): string {
  const used = amounts(info.used);
  const back = { ...nothing, ...own };
  const parts: string[] = [];
  for (const kind of kinds) {
    const limit = limitOf(info.limits, kind);
    if (limit === null) continue;
    const left = Math.max(0, limit - used[kind] + back[kind]);
    const text = format(kind, left);
    if (kind === 'workspaces') parts.push(`${text} ${left === 1 ? 'workspace' : 'workspaces'}`);
    else parts.push(`${text} ${kind === 'cpu' ? 'CPU' : kind}`);
  }
  return parts.join(' · ');
}

// shortages names every limit a need exceeds and what helps (FP9-F-13).
export function shortages(
  info: LimitsInfo,
  need: Partial<Amounts>,
  own: Partial<Amounts> = {},
): string[] {
  const used = amounts(info.used);
  const back = { ...nothing, ...own };
  const out: string[] = [];
  for (const kind of kinds) {
    const limit = limitOf(info.limits, kind);
    const wanted = need[kind] ?? 0;
    if (limit === null || wanted <= 0) continue;
    const left = limit - used[kind] + back[kind];
    // Sums of decimal fractions are not exact.
    if (wanted <= left + 1e-9) continue;
    const rest = format(kind, Math.max(0, left));
    if (kind === 'workspaces') {
      out.push(
        `The limit of ${limit} ${limit === 1 ? 'workspace' : 'workspaces'} is reached: delete one first.`,
      );
    } else if (kind === 'storage') {
      out.push(
        `Not enough storage: ${format(kind, wanted)} needed, ${rest} left of ${format(kind, limit)}. ` +
          `Choose less, or delete a retained volume or a workspace with its data.`,
      );
    } else {
      out.push(
        `Not enough ${kind === 'cpu' ? 'CPU' : 'memory'}: ${format(kind, wanted)} needed, ${rest} left of ` +
          `${format(kind, limit)}. Choose less${used[kind] > back[kind] ? ', or stop another workspace' : ''}.`,
      );
    }
  }
  return out;
}

// The limits as text fields; empty is unlimited.
export interface LimitsForm {
  workspaces: string;
  cpu: string;
  memory: string;
  storage: string;
}

export function toForm(l: Limits): LimitsForm {
  return {
    workspaces: l.workspaces === undefined ? '' : String(l.workspaces),
    cpu: l.cpu ?? '',
    memory: l.memory ?? '',
    storage: l.storage ?? '',
  };
}

export function fromForm(f: LimitsForm): Limits {
  const out: Limits = {};
  if (f.workspaces.trim()) out.workspaces = Number(f.workspaces);
  for (const kind of ['cpu', 'memory', 'storage'] as const) {
    if (f[kind].trim()) out[kind] = f[kind].trim();
  }
  return out;
}

export function workspacesRule(value: string): true | string {
  const text = String(value ?? '').trim();
  return (
    text === '' || (/^[0-9]{1,4}$/.test(text) && Number(text) <= 1000) || 'A number from 0 to 1000'
  );
}

export function quantityRule(example: string, required = false) {
  return (value: string): true | string => {
    const text = String(value ?? '').trim();
    if (text === '') return !required || `Required, e.g. ${example}`;
    return (parseQuantity(text) ?? 0) > 0 || `Greater than 0, e.g. ${example}`;
  };
}

// sizeRule is quantityRule for memory and storage: "10" means 10 bytes to Kubernetes, but 10Gi to
// people (FP9-F-01).
export function sizeRule(example: string, required = false) {
  const rule = quantityRule(example, required);
  return (value: string): true | string => {
    const text = String(value ?? '').trim();
    const ok = rule(text);
    if (ok !== true || text === '' || (parseQuantity(text) ?? 0) >= 2 ** 20) return ok;
    return /^[0-9.]+$/.test(text)
      ? `Add a unit, e.g. ${text}Gi; ${text} alone means bytes`
      : `At least 1Mi, e.g. ${example}`;
  };
}

export function validForm(f: LimitsForm): boolean {
  return (
    workspacesRule(f.workspaces) === true &&
    quantityRule('8')(f.cpu) === true &&
    [f.memory, f.storage].every((v) => sizeRule('16Gi')(v) === true)
  );
}

// limitsText describes limits in one line, e.g. "5 workspaces · 8 CPU · 16Gi memory".
export function limitsText(l: Limits): string {
  const parts: string[] = [];
  if (l.workspaces !== undefined) {
    parts.push(`${l.workspaces} ${l.workspaces === 1 ? 'workspace' : 'workspaces'}`);
  }
  if (l.cpu) parts.push(`${l.cpu} CPU`);
  if (l.memory) parts.push(`${l.memory} memory`);
  if (l.storage) parts.push(`${l.storage} storage`);
  return parts.join(' · ') || 'no limits';
}

// belowUse names the limits that are lower than what is in use (FP9-F-15).
export function belowUse(l: Limits, used: Used): string[] {
  return useRows({ limits: l, used, retainedStorage: '0' })
    .filter((r) => r.over)
    .map((r) => `${r.title}: ${r.used} in use, limit ${r.limit}`);
}
