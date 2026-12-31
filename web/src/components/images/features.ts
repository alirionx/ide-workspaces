// Helpers for the Features of an image and their catalog (FP-18), kept free of Vue so they are easy
// to test.
import type { FeatureOption } from '../../api/images';

// baseID returns a Feature ID without its tag or digest, in lower case as the build uses it. A
// colon before the last slash belongs to a port.
export function baseID(id: string): string {
  const s = id.trim().toLowerCase().split('@')[0]!;
  const colon = s.lastIndexOf(':');
  return colon > s.lastIndexOf('/') ? s.slice(0, colon) : s;
}

// majorOf returns the major version of a reference, or '' if it names none, e.g. :latest.
export function majorOf(id: string): string {
  const s = id.trim().split('@')[0]!;
  return /:(\d+)(\.\d+)*$/.exec(s.slice(s.lastIndexOf('/') + 1))?.[1] ?? '';
}

// lookupID returns what to ask the catalog for, or '' while an ID is incomplete.
export function lookupID(id: string): string {
  const base = baseID(id);
  return /^[a-z0-9.-]+(:\d+)?(\/[a-z0-9._-]+){2,}$/.test(base) && !base.endsWith('.') ? base : '';
}

// optionNames returns the options set in the JSON text, or null if it is no JSON object.
export function optionNames(text: string): string[] | null {
  const options = parse(text);
  return options && Object.keys(options);
}

// withOption adds an option with its default to the JSON text and keeps what is there. Invalid JSON
// and an option that is set stay as they are (FP18-F-06).
export function withOption(text: string, option: FeatureOption): string {
  const options = parse(text);
  if (!options || Object.hasOwn(options, option.name)) return text;
  return JSON.stringify({ ...options, [option.name]: option.default });
}

function parse(text: string): Record<string, unknown> | null {
  if (text.trim() === '') return {};
  try {
    const v: unknown = JSON.parse(text);
    if (v !== null && typeof v === 'object' && !Array.isArray(v))
      return v as Record<string, unknown>;
  } catch {
    // null below; the form shows the error
  }
  return null;
}

// aboutOption describes an option in one line: its text, the values and the default.
export function aboutOption(o: FeatureOption): string {
  const values = o.type === 'boolean' ? 'true or false' : (o.values ?? []).join(', ');
  return [
    o.description && (/[.!?]$/.test(o.description) ? o.description : `${o.description}.`),
    values && `${o.fixed || o.type === 'boolean' ? 'Allowed' : 'E.g.'}: ${values}.`,
    `Default: ${o.default === '' ? 'none' : String(o.default)}.`,
  ]
    .filter((s) => s)
    .join(' ');
}
