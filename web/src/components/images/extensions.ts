// Rules and helpers for the VS Code extensions and settings of an image (FP16-F-01, FP16-F-02),
// kept free of Vue so they are easy to test.
import { stripJsonc } from './devcontainer';

// The backend's limits (imagedef).
export const maxExtensions = 50;
export const maxSettingsLength = 32 * 1024;
const extensionRE =
  /^([a-z0-9][a-z0-9-]*\.[a-z0-9][a-z0-9-]*)(?:@(\d+\.\d+\.\d+(?:-[0-9a-z.-]+)?))?$/i;

export interface ExtensionRef {
  id: string;
  // Empty: the newest stable version when the image is built.
  version: string;
}

// parseExtension splits <publisher>.<name>[@<version>]; null when it is neither.
export function parseExtension(text: string): ExtensionRef | null {
  const m = extensionRE.exec(text.trim());
  return m && text.trim().length <= 256 ? { id: m[1]!, version: m[2] ?? '' } : null;
}

// extensionErrors checks the rows of the form, one message per row, empty when fine. Empty rows
// are fine: they are dropped.
export function extensionErrors(rows: string[]): string[] {
  const seen = new Set<string>();
  return rows.map((row) => {
    if (row.trim() === '') return '';
    const ref = parseExtension(row);
    if (!ref) return 'Use publisher.name or publisher.name@1.2.3, e.g. redhat.vscode-yaml.';
    const id = ref.id.toLowerCase();
    if (seen.has(id)) return `${ref.id} is listed twice.`;
    seen.add(id);
    return '';
  });
}

function isObject(v: unknown): v is Record<string, unknown> {
  return v !== null && typeof v === 'object' && !Array.isArray(v);
}

// parseSettings reads the settings field: empty, or a JSON object, with comments and trailing
// commas as in VS Code's own settings.json. It throws an Error with a readable message.
export function parseSettings(text: string): Record<string, unknown> {
  if (text.trim() === '') return {};
  let value: unknown;
  try {
    value = JSON.parse(stripJsonc(text));
  } catch (e) {
    throw new Error(`Not valid JSON: ${(e as Error).message}`, { cause: e });
  }
  if (!isObject(value)) {
    throw new Error('Settings are one JSON object, e.g. {"editor.formatOnSave": true}.');
  }
  if (new TextEncoder().encode(JSON.stringify(value)).length > maxSettingsLength) {
    throw new Error(`Settings have at most ${maxSettingsLength / 1024} KiB.`);
  }
  return value;
}

export function settingsError(text: string): string {
  try {
    parseSettings(text);
    return '';
  } catch (e) {
    return (e as Error).message;
  }
}

export function settingsText(settings: Record<string, unknown>): string {
  return Object.keys(settings).length ? JSON.stringify(settings, null, 2) : '';
}
