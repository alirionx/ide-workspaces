// Import of an existing devcontainer.json into a new image (FP12-F-09). Everything happens in the
// browser: the file is pasted or chosen, never fetched by the web UI. The result only prefills the
// image dialog; nothing changes until the user saves through the API of FP11-F-04.
import type { Tool } from '../../api/images';
import type { FeatureRow } from './images';

// A devcontainer.json is small; anything larger is not one.
export const maxImportSize = 256 * 1024;

// The backend's rules (imagedef): a Feature in an OCI registry with an optional tag or digest,
// option names, and the limits of an image name.
const featureRE =
  /^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]+)?(\/[a-z0-9]+([._-][a-z0-9]+)*)+(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}|@sha256:[a-f0-9]{64})?$/;
const optionRE = /^[A-Za-z_][A-Za-z0-9_-]{0,63}$/;
const maxNameLength = 63;

// One key, Feature or option that the import leaves out, with the reason shown to the user.
export interface Skipped {
  key: string;
  reason: string;
}

export interface ImportResult {
  // The suggested image name, already adjusted to the naming rules; empty without a usable name.
  name: string;
  features: FeatureRow[];
  // VS Code extensions and settings (FP16-F-03); whether Open VSX has them is checked in the form.
  extensions: string[];
  settings: Record<string, unknown>;
  // Command-line tools of a file made by ide-workspaces (FP19-F-07), checked in the form.
  tools: Tool[];
  // The image of the devcontainer.json, shown as a hint only: the base image stays the default.
  image: string;
  skipped: Skipped[];
}

const lifecycle = 'Lifecycle commands do not run in workspaces; put the setup into a Feature.';
const ports = 'Ports are not forwarded; workspaces serve only code-server.';
const env = 'Environment variables are not imported.';
const container = 'Workspaces run with a fixed, locked-down container configuration.';
const user = 'Images always run as the user coder of the base image.';
const compose = 'Docker Compose setups are not supported; images build from Features.';

// The reasons for the keys the import knows; any other key is "not used by ide-workspaces".
const reasons: Record<string, string> = {
  build: 'Dockerfile builds are not supported; images build from Features on the base image.',
  dockerFile: 'Dockerfile builds are not supported; images build from Features on the base image.',
  context: 'Dockerfile builds are not supported; images build from Features on the base image.',
  dockerComposeFile: compose,
  service: compose,
  runServices: compose,
  initializeCommand: lifecycle,
  onCreateCommand: lifecycle,
  updateContentCommand: lifecycle,
  postCreateCommand: lifecycle,
  postStartCommand: lifecycle,
  postAttachCommand: lifecycle,
  waitFor: lifecycle,
  forwardPorts: ports,
  appPort: ports,
  portsAttributes: ports,
  otherPortsAttributes: ports,
  containerEnv: env,
  remoteEnv: env,
  mounts: 'Mounts are not supported; a workspace has its home volume.',
  workspaceMount: 'Mounts are not supported; a workspace has its home volume.',
  workspaceFolder: 'Workspaces open the home directory.',
  runArgs: container,
  privileged: container,
  capAdd: container,
  securityOpt: container,
  init: container,
  overrideCommand: container,
  shutdownAction: container,
  hostRequirements: 'Resources come from the workspace template.',
  remoteUser: user,
  containerUser: user,
  updateRemoteUserUID: user,
  userEnvProbe: user,
  overrideFeatureInstallOrder: 'The Dev Containers CLI orders Features by their dependencies.',
};

// stripJsonc turns JSON with comments and trailing commas into JSON. Comments become spaces, so
// positions in parse errors stay right.
export function stripJsonc(text: string): string {
  const out: string[] = [];
  let i = 0;
  let inString = false;
  while (i < text.length) {
    const c = text[i]!;
    const next = text[i + 1];
    if (inString) {
      out.push(c);
      if (c === '\\' && next !== undefined) {
        out.push(next);
        i += 2;
        continue;
      }
      if (c === '"') inString = false;
      i++;
    } else if (c === '"') {
      inString = true;
      out.push(c);
      i++;
    } else if (c === '/' && next === '/') {
      while (i < text.length && text[i] !== '\n') {
        out.push(' ');
        i++;
      }
    } else if (c === '/' && next === '*') {
      const end = text.indexOf('*/', i + 2);
      const stop = end < 0 ? text.length : end + 2;
      for (; i < stop; i++) out.push(text[i] === '\n' ? '\n' : ' ');
    } else {
      out.push(c);
      i++;
    }
  }
  // Trailing commas: a comma outside strings followed only by whitespace and } or ].
  const json = out.join('');
  const result: string[] = [];
  inString = false;
  for (let j = 0; j < json.length; j++) {
    const c = json[j]!;
    if (inString) {
      if (c === '\\') {
        result.push(c, json[j + 1] ?? '');
        j++;
        continue;
      }
      if (c === '"') inString = false;
    } else if (c === '"') {
      inString = true;
    } else if (c === ',') {
      let k = j + 1;
      while (k < json.length && /\s/.test(json[k]!)) k++;
      if (json[k] === '}' || json[k] === ']') {
        result.push(' ');
        continue;
      }
    }
    result.push(c);
  }
  return result.join('');
}

// imageName adjusts a name to the naming rules of an image: lowercase letters or digits,
// separated by single dots, dashes or underscores, at most 63 characters.
export function imageName(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/[._-]{2,}/g, (s) => s[0]!)
    .replace(/^[._-]+/, '')
    .slice(0, maxNameLength)
    .replace(/[._-]+$/, '');
}

function isObject(v: unknown): v is Record<string, unknown> {
  return v !== null && typeof v === 'object' && !Array.isArray(v);
}

function featureReason(id: string): string {
  if (id.startsWith('./') || id.startsWith('../')) {
    return 'Local Features are not supported; publish it to a registry and reference it there.';
  }
  if (/^https?:\/\//.test(id)) {
    return 'Tarball URLs are not supported; reference the Feature in an OCI registry.';
  }
  return 'Not a Feature in an OCI registry such as ghcr.io/devcontainers/features/node:1 (legacy IDs are not supported).';
}

// importFeature turns one entry of features into a row; options that the backend refuses are
// left out. A string value is the shorthand for the option version.
function importFeature(id: string, value: unknown, skipped: Skipped[]): FeatureRow | null {
  if (!featureRE.test(id) || id.length > 256) {
    skipped.push({ key: `features: ${id}`, reason: featureReason(id) });
    return null;
  }
  const raw: Record<string, unknown> =
    typeof value === 'string' ? { version: value } : isObject(value) ? value : {};
  const options: Record<string, string | boolean> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (optionRE.test(k) && (typeof v === 'string' || typeof v === 'boolean')) {
      options[k] = v;
    } else if (optionRE.test(k) && typeof v === 'number') {
      options[k] = String(v);
    } else {
      skipped.push({
        key: `features: ${id}: ${k}`,
        reason: 'Options are strings or booleans with a plain name.',
      });
    }
  }
  return { id, options: Object.keys(options).length ? JSON.stringify(options) : '' };
}

// importVSCode takes the extensions and settings of customizations.vscode (FP16-F-03).
function importVSCode(value: Record<string, unknown>, result: ImportResult): void {
  const prefix = 'customizations: vscode: ';
  for (const [key, v] of Object.entries(value)) {
    if (key === 'extensions' && Array.isArray(v)) {
      for (const e of v) {
        if (typeof e === 'string' && !e.startsWith('-')) {
          if (!result.extensions.includes(e)) result.extensions.push(e);
        } else {
          result.skipped.push({
            key: `${prefix}extensions: ${String(e)}`,
            reason: 'Only extensions of the list are installed, so there is nothing to exclude.',
          });
        }
      }
    } else if (key === 'settings' && isObject(v)) {
      result.settings = v;
    } else {
      result.skipped.push({ key: prefix + key, reason: 'Not used by ide-workspaces.' });
    }
  }
}

const toolKeys = ['name', 'version', 'github', 'url', 'sha256'];

// importOwn takes the command-line tools of customizations.ide-workspaces (FP19-F-07).
function importOwn(value: Record<string, unknown>, result: ImportResult): void {
  const prefix = 'customizations: ide-workspaces: ';
  for (const [key, v] of Object.entries(value)) {
    if (key !== 'tools' || !Array.isArray(v)) {
      result.skipped.push({ key: prefix + key, reason: 'Set it in the form.' });
      continue;
    }
    for (const t of v) {
      if (
        isObject(t) &&
        typeof t.name === 'string' &&
        Object.entries(t).every(([k, x]) => toolKeys.includes(k) && typeof x === 'string')
      ) {
        result.tools.push({ ...t, name: t.name });
      } else {
        result.skipped.push({
          key: `${prefix}tools: ${JSON.stringify(t)}`,
          reason: 'A tool has a name and optionally a version, a GitHub repository or a URL.',
        });
      }
    }
  }
}

// importDevcontainer reads a devcontainer.json; it throws an Error with a readable message when
// the text is no JSON object.
export function importDevcontainer(text: string): ImportResult {
  if (text.length > maxImportSize) {
    throw new Error(`The file is larger than ${maxImportSize / 1024} KiB.`);
  }
  let doc: unknown;
  try {
    doc = JSON.parse(stripJsonc(text));
  } catch (e) {
    throw new Error(`This is no valid devcontainer.json: ${(e as Error).message}`, { cause: e });
  }
  if (!isObject(doc)) throw new Error('A devcontainer.json is a JSON object.');

  const result: ImportResult = {
    name: '',
    features: [],
    extensions: [],
    settings: {},
    tools: [],
    image: '',
    skipped: [],
  };
  for (const [key, value] of Object.entries(doc)) {
    if (key === 'name' && typeof value === 'string') {
      result.name = imageName(value);
    } else if (key === 'image' && typeof value === 'string') {
      result.image = value;
    } else if (key === 'features' && isObject(value)) {
      for (const [id, options] of Object.entries(value)) {
        const row = importFeature(id, options, result.skipped);
        if (row) result.features.push(row);
      }
    } else if (key === 'customizations' && isObject(value)) {
      for (const [tool, v] of Object.entries(value)) {
        if (tool === 'vscode' && isObject(v)) {
          importVSCode(v, result);
        } else if (tool === 'ide-workspaces' && isObject(v)) {
          importOwn(v, result);
        } else {
          result.skipped.push({
            key: `customizations: ${tool}`,
            reason: 'Only the customizations of VS Code and ide-workspaces are used.',
          });
        }
      }
    } else {
      result.skipped.push({ key, reason: reasons[key] ?? 'Not used by ide-workspaces.' });
    }
  }
  return result;
}
