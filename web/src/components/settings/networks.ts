// Helpers for the blocked networks of the Settings page (FP9-F-20, FP9-F-21).

function ipv4(address: string): number | null {
  const parts = address.split('.');
  if (parts.length !== 4) return null;
  let n = 0;
  for (const p of parts) {
    if (!/^[0-9]{1,3}$/.test(p) || Number(p) > 255) return null;
    n = n * 256 + Number(p);
  }
  return n;
}

// range returns the first and last address of an IPv4 range.
function range(cidr: string): [number, number] | null {
  const [address = '', bits = ''] = cidr.split('/');
  const start = ipv4(address);
  if (start === null || !/^[0-9]{1,2}$/.test(bits) || Number(bits) > 32) return null;
  return [start, start + 2 ** (32 - Number(bits)) - 1];
}

function overlap(a: string, b: string): boolean {
  const x = range(a);
  const y = range(b);
  return !!x && !!y && x[0] <= y[1] && y[0] <= x[1];
}

const privateRanges = ['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '100.64.0.0/10'];

// opened returns the ranges that are blocked now and no longer in the new list.
export function opened(now: string[], next: string[]): string[] {
  return now.filter((c) => !next.includes(c));
}

// risks explains what becomes reachable with these ranges.
export function risks(ranges: string[]): string[] {
  const out: string[] = [];
  if (ranges.some((r) => overlap(r, '169.254.0.0/16') || /^fe[89ab]/i.test(r))) {
    out.push(
      'Cloud metadata (169.254.169.254) may hand out credentials of the node to every workspace.',
    );
  }
  if (ranges.some((r) => privateRanges.some((p) => overlap(r, p)) || /^f[cd]/i.test(r))) {
    out.push(
      'Private ranges usually hold the pods, services and nodes of the cluster and your internal network.',
    );
  }
  return out;
}

// cidrRule is an early check; the server checks the canonical form.
export function cidrRule(value: string): true | string {
  const text = String(value ?? '').trim();
  if (text === '') return true;
  const [address = '', bits = '', rest] = text.split('/');
  const v6 = address.includes(':') && /^[0-9a-fA-F:]+$/.test(address);
  const ok =
    rest === undefined &&
    /^[0-9]{1,3}$/.test(bits) &&
    Number(bits) > 0 &&
    (v6 ? Number(bits) <= 128 : range(text) !== null);
  return ok || 'An IP range, e.g. 203.0.113.0/24 or 2001:db8::/32';
}
