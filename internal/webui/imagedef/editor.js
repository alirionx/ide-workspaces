// Puts the VS Code extensions and settings of a devcontainer.json into an image of ide-workspaces.
//   editor.js check <file>    prints yes or no: whether the file names any; fails if they are invalid
//   editor.js install <file>  installs them; runs as root while the image is built
'use strict';
const { spawnSync } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const extensionRE = /^([a-z0-9][a-z0-9-]*\.[a-z0-9][a-z0-9-]*)(@\d+\.\d+\.\d+(-[0-9a-z.-]+)?)?$/i;
const isObject = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
const readJSON = (file) => JSON.parse(fs.readFileSync(file, 'utf8'));

function read(file) {
  const { extensions = [], settings = {} } = readJSON(file).customizations?.vscode ?? {};
  if (!Array.isArray(extensions)) throw new Error('customizations.vscode.extensions is not a list');
  for (const e of extensions) {
    if (typeof e !== 'string' || !extensionRE.test(e)) {
      throw new Error(`${JSON.stringify(e)} is not an extension such as redhat.vscode-yaml or redhat.vscode-yaml@1.15.0`);
    }
  }
  if (!isObject(settings)) throw new Error('customizations.vscode.settings is not an object');
  return { extensions, settings };
}

// The extensions in a directory: lower-case ID -> their directories.
function installed(dir) {
  const found = new Map();
  for (const entry of fs.readdirSync(dir)) {
    const manifest = path.join(dir, entry, 'package.json');
    if (!fs.existsSync(manifest)) continue;
    const { publisher, name, version } = readJSON(manifest);
    const id = `${publisher}.${name}`.toLowerCase();
    found.set(id, [...(found.get(id) ?? []), { entry, version }]);
  }
  return found;
}

// removeBuiltin drops other versions of extensions, e.g. those of a base image with its own ones.
function removeBuiltin(builtin, ids) {
  const present = installed(builtin);
  for (const id of ids) {
    for (const { entry } of present.get(id) ?? []) fs.rmSync(path.join(builtin, entry), { recursive: true });
  }
}

// copy copies a tree owned by root and readable by everyone.
function copy(from, to) {
  fs.cpSync(from, to, { recursive: true, verbatimSymlinks: true });
  const result = spawnSync('chmod', ['-R', 'u=rwX,go=rX', to], { stdio: 'inherit' });
  if (result.status !== 0) throw new Error(`cannot set the mode of ${to}`);
}

// installExtensions installs them as built-in extensions of code-server. A temporary home keeps
// the image's home free of files of root.
function installExtensions(codeServer, builtin, extensions) {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ide-editor-'));
  const target = path.join(home, 'extensions');
  removeBuiltin(builtin, extensions.map((e) => e.split('@')[0].toLowerCase()));
  const args = ['--user-data-dir', path.join(home, 'data'), '--extensions-dir', target];
  for (const e of extensions) args.push('--install-extension', e);
  const env = { PATH: process.env.PATH, HOME: home, NODE_NO_WARNINGS: '1' };
  for (const k of ['http_proxy', 'https_proxy', 'no_proxy', 'HTTP_PROXY', 'HTTPS_PROXY', 'NO_PROXY']) {
    if (process.env[k]) env[k] = process.env[k];
  }
  const result = spawnSync(codeServer, args, { env, stdio: 'inherit' });
  if (result.status !== 0) throw new Error('code-server could not install all extensions, see above');
  const added = installed(target);
  removeBuiltin(builtin, added.keys());
  for (const [id, [{ entry, version }]] of added) {
    copy(path.join(target, entry), path.join(builtin, entry));
    console.log(`Installed ${id}@${version}`);
  }
  fs.rmSync(home, { recursive: true });
}

// installSettings writes the settings as defaults of an extension of its own; the user's settings
// win over them. Its directory sorts last, so its defaults for a language win over those of other
// extensions. Settings of a base image with its own ones are kept unless they are set again.
function installSettings(builtin, settings) {
  const dir = path.join(builtin, 'zz-ide-workspaces.image-settings');
  const manifest = path.join(dir, 'package.json');
  const before = fs.existsSync(manifest) ? readJSON(manifest).contributes.configurationDefaults : {};
  fs.mkdirSync(dir, { recursive: true, mode: 0o755 });
  fs.writeFileSync(
    manifest,
    JSON.stringify({
      name: 'image-settings',
      displayName: 'Settings of the workspace image',
      description: 'Default editor settings of this workspace image; your own settings win.',
      publisher: 'ide-workspaces',
      version: '1.0.0',
      engines: { vscode: '*' },
      contributes: { configurationDefaults: { ...before, ...settings } },
    }),
    { mode: 0o644 },
  );
  console.log(`Set the defaults of ${Object.keys(settings).length} setting(s)`);
}

function install(file) {
  const { extensions, settings } = read(file);
  const root = '/usr/lib/code-server';
  const codeServer = path.join(root, 'bin/code-server');
  if (!fs.existsSync(codeServer)) {
    throw new Error('the image has no code-server; it must build on ide-workspaces-devbox-base');
  }
  const builtin = path.join(root, 'lib/vscode/extensions');
  if (extensions.length) installExtensions(codeServer, builtin, extensions);
  if (Object.keys(settings).length) installSettings(builtin, settings);
}

try {
  const [command, file] = process.argv.slice(2);
  if (command === 'install') {
    install(file);
  } else {
    const { extensions, settings } = read(file);
    console.log(extensions.length || Object.keys(settings).length ? 'yes' : 'no');
  }
} catch (e) {
  console.error(`error: ${e.message}`);
  process.exit(1);
}
