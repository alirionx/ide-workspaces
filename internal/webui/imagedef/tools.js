// Puts the command-line tools of a devcontainer.json into an image of ide-workspaces (FP-19,
// ADR-0030).
//   tools.js check <file>    prints yes or no: whether the file names any; fails if they are invalid
//   tools.js download <file> <dir> <plan>  installs them below <dir> and writes to <plan> what to link;
//                            runs in the base image, before any Feature, as it may see the token
//   tools.js link <plan>     links the programs in the image, after the directory was copied
//   tools.js complete        adds the bash completions of the installed tools that offer them
'use strict';
const { spawnSync } = require('child_process');
const crypto = require('crypto');
const fs = require('fs');
const os = require('os');
const path = require('path');

// The pinned mise with the checksums of its programs, written by hack/tools-list.sh.
const mise = {
  version: 'v2026.12.20',
  x64: '8136a942406dbe008a5766ee59b796b043ea309aa2836b21b6c0c31eb3fd1144',
  arm64: 'd0aba6e7f6f852470712f09608aea8ada5a64e2eeb7731284d86591501b45299',
};
const root = '/opt/ide-tools';
const bin = '/usr/local/bin';
const completions = '/usr/local/share/bash-completion/completions';
const maxTools = 50;
// Programs the workspace itself needs; no tool replaces or hides them.
const platform = ['ide-entrypoint', 'docker', 'code-server', 'tini'];
// The backends that download a ready-made program and run nothing.
const backends = ['aqua', 'github', 'gitlab', 'http'];

// The same rules as in definition.go. mise runs templates in its configuration, so braces, quotes
// and white space never get there.
const patterns = {
  name: /^[a-z0-9][a-z0-9._-]{0,62}$/,
  version: /^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$/,
  github: /^[A-Za-z0-9][A-Za-z0-9-]{0,38}\/[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}$/,
  url: /^https:\/\/[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]{1,5})?\/[A-Za-z0-9._~\/%+=&?@:,-]{1,1000}$/,
  sha256: /^[a-f0-9]{64}$/,
};

const readJSON = (file) => JSON.parse(fs.readFileSync(file, 'utf8'));

function validate(tool) {
  const text = JSON.stringify(tool);
  if (tool === null || typeof tool !== 'object' || Array.isArray(tool)) throw new Error(`${text} is not a tool`);
  for (const [key, value] of Object.entries(tool)) {
    if (!patterns[key]) throw new Error(`the tool ${text} has the unknown key ${JSON.stringify(key)}`);
    if (typeof value !== 'string' || !patterns[key].test(value)) throw new Error(`the tool ${text} has an invalid ${key}`);
  }
  if (!tool.name) throw new Error(`the tool ${text} has no name`);
  if (platform.includes(tool.name)) throw new Error(`the tool ${tool.name} would replace a program of the workspace`);
  if (tool.version === 'system') throw new Error(`the tool ${tool.name} has an invalid version`);
  if (tool.url ? !tool.sha256 || tool.version || tool.github : tool.sha256) {
    throw new Error(`the tool ${tool.name} needs url and sha256 together, and neither version nor github with them`);
  }
}

// The name of a tool in the configuration of mise.
const key = (tool) => (tool.url ? `http:${tool.name}` : tool.github ? `github:${tool.github}` : tool.name);
const label = (tool) => (tool.version ? `${tool.name} ${tool.version}` : tool.name);

function read(file) {
  const tools = readJSON(file).customizations?.['ide-workspaces']?.tools ?? [];
  if (!Array.isArray(tools)) throw new Error('customizations.ide-workspaces.tools is not a list');
  if (tools.length > maxTools) throw new Error(`an image has at most ${maxTools} tools`);
  tools.forEach(validate);
  const seen = new Set();
  for (const tool of tools) {
    for (const id of new Set([tool.name, key(tool).toLowerCase()])) {
      if (seen.has(id)) throw new Error(`the tool ${tool.name} is listed twice`);
      seen.add(id);
    }
  }
  return tools;
}

function run(command, args, options) {
  const result = spawnSync(command, args, { encoding: 'utf8', maxBuffer: 64 << 20, ...options });
  if (result.error) throw result.error;
  return result;
}

// downloadMise fetches the pinned program and checks it before it ever runs.
function downloadMise(dir) {
  const arch = process.arch;
  if (!mise[arch]) throw new Error(`there are no command-line tools for the architecture ${arch}`);
  const file = path.join(dir, 'mise');
  const url = `https://github.com/jdx/mise/releases/download/${mise.version}/mise-${mise.version}-linux-${arch}`;
  const result = run('curl', ['-fsSL', '--retry', '5', '--retry-all-errors', '-o', file, url], { stdio: 'inherit' });
  if (result.status !== 0) throw new Error('mise could not be downloaded');
  const sum = crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
  if (sum !== mise[arch]) throw new Error('the checksum of mise is wrong');
  fs.chmodSync(file, 0o755);
  return file;
}

// environment keeps everything mise writes in the temporary directory, except the tools in data. A
// mise that a Feature brings along, and its configuration, are left alone.
function environment(work, data) {
  const env = {
    PATH: process.env.PATH,
    HOME: work,
    MISE_DATA_DIR: data,
    MISE_CONFIG_DIR: path.join(work, 'config'),
    MISE_CACHE_DIR: path.join(work, 'cache'),
    MISE_STATE_DIR: path.join(work, 'state'),
    MISE_SYSTEM_DIR: path.join(work, 'system'),
    MISE_SYSTEM_CONFIG_DIR: path.join(work, 'system'),
    MISE_YES: '1',
    MISE_USE_VERSIONS_HOST_TRACK: '0',
  };
  for (const k of ['http_proxy', 'https_proxy', 'no_proxy', 'HTTP_PROXY', 'HTTPS_PROXY', 'NO_PROXY']) {
    if (process.env[k]) env[k] = process.env[k];
  }
  const token = '/run/secrets/github_token';
  if (fs.existsSync(token)) env.GITHUB_TOKEN = fs.readFileSync(token, 'utf8').trim();
  return env;
}

// configuration writes config.toml; the patterns leave only text that JSON and TOML quote alike.
function configuration(tools) {
  const lines = tools.map((tool) => {
    const q = JSON.stringify;
    if (!tool.url) return `${q(key(tool))} = ${q(tool.version ?? 'latest')}`;
    return `${q(key(tool))} = { version = ${q(tool.sha256)}, url = ${q(tool.url)}, checksum = ${q(`sha256:${tool.sha256}`)} }`;
  });
  return `[tools]\n${lines.join('\n')}\n`;
}

const isProgram = (file) => {
  const stat = fs.statSync(file, { throwIfNoEntry: false });
  if (!stat?.isFile() || !(stat.mode & 0o111) || /\.so(\.|$)/.test(file)) return false;
  const start = Buffer.alloc(4);
  const fd = fs.openSync(file, 'r');
  fs.readSync(fd, start, 0, 4, 0);
  fs.closeSync(fd);
  return start.toString('latin1') === '\x7fELF' || start.toString('latin1', 0, 2) === '#!';
};
const programsIn = (dir) =>
  fs.existsSync(dir) ? fs.readdirSync(dir).filter((f) => isProgram(path.join(dir, f))).map((f) => path.join(dir, f)) : [];

function walk(dir) {
  const below = fs.readdirSync(dir, { withFileTypes: true }).filter((e) => e.isDirectory());
  return [...programsIn(dir), ...below.flatMap((e) => walk(path.join(dir, e.name)))];
}

// programsOf returns the programs of an installed tool: its own ones (name -> file) and others that
// came along, such as the kubectl of oc.
function programsOf(tool, dirs, installPath, declared) {
  const own = new Map();
  let files = dirs.flatMap(programsIn);
  if (tool.github || tool.url) {
    // The program may lie anywhere in the archive and carry a platform in its name.
    files = [...new Set([...files, ...walk(installPath)])];
    const named = files.find((f) => path.basename(f) === tool.name) ?? (files.length === 1 ? files[0] : undefined);
    if (!named) {
      const found = files.map((f) => path.basename(f)).join(', ') || 'none';
      throw new Error(`the download of the tool ${tool.name} has no program of that name; it has: ${found}`);
    }
    own.set(tool.name, named);
    return { own, others: [] };
  }
  for (const name of declared.length ? declared : files.map((f) => path.basename(f))) {
    const file = files.find((f) => path.basename(f) === name);
    if (file) own.set(name, file);
  }
  if (!own.size) throw new Error(`the tool ${tool.name} has no program for this architecture`);
  const known = new Set([...own.values()].map((f) => fs.realpathSync(f)));
  return { own, others: files.filter((f) => !known.has(fs.realpathSync(f))) };
}

// link decides which tool a program comes from (FP19-F-12): the tool of that name, then the first
// tool it belongs to, both also over a program of a Feature; programs that only came along fill gaps.
function link(installed) {
  const owners = new Map();
  const claim = (tool, name, file) => {
    if (platform.includes(name)) throw new Error(`the tool ${tool.name} would replace the program ${name} of the workspace`);
    if (!owners.has(name)) owners.set(name, { tool, file });
  };
  for (const { tool, own } of installed) if (own.has(tool.name)) claim(tool, tool.name, own.get(tool.name));
  for (const { tool, own } of installed) for (const [name, file] of own) claim(tool, name, file);
  for (const { tool, others } of installed) {
    for (const file of others) {
      const name = path.basename(file);
      if (!platform.includes(name) && !fs.existsSync(path.join(bin, name))) claim(tool, name, file);
    }
  }
  const before = process.env.PATH.split(':');
  for (const [name, { tool, file }] of owners) {
    const target = path.join(bin, name);
    fs.rmSync(target, { force: true });
    fs.symlinkSync(file, target);
    const first = before.slice(0, Math.max(before.indexOf(bin), 0)).find((dir) => isProgram(path.join(dir, name)));
    if (first) console.log(`Note: ${path.join(first, name)} of a Feature comes before the ${name} of ${tool.name}`);
  }
  return owners;
}

// clean leaves only the tools: no downloads, no shims, no files and version links of mise.
function clean(data) {
  for (const entry of fs.readdirSync(data)) {
    if (entry !== 'installs') fs.rmSync(path.join(data, entry), { recursive: true });
  }
  const installs = path.join(data, 'installs');
  for (const tool of fs.readdirSync(installs, { withFileTypes: true })) {
    const dir = path.join(installs, tool.name);
    if (!tool.isDirectory()) {
      fs.rmSync(dir);
      continue;
    }
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const file = path.join(dir, entry.name);
      if (!entry.isDirectory()) fs.rmSync(file);
      else fs.rmSync(path.join(file, '.mise-install-options.toml'), { force: true });
    }
  }
  for (const args of [['chown', '-hR', '0:0', data], ['chmod', '-R', 'u=rwX,go=rX', data]]) {
    if (run(args[0], args.slice(1), { stdio: 'inherit' }).status !== 0) throw new Error(`cannot set the owner and mode of ${data}`);
  }
}

// download installs the tools and moves them below dir, where they lie as they will in the image. It
// runs in the image that the definition names, not in the one with the Features: those run as root and
// could replace any program there, and this step may read the token (ADR-0030).
function download(file, dir, plan) {
  const tools = read(file);
  fs.mkdirSync(dir, { recursive: true, mode: 0o755 });
  fs.writeFileSync(plan, '[]');
  if (!tools.length) return;
  const work = fs.mkdtempSync(path.join(os.tmpdir(), 'ide-tools-'));
  try {
    // An image may build on one that has tools already; each layer of tools has a directory.
    fs.mkdirSync(root, { recursive: true, mode: 0o755 });
    const data = path.join(root, String(fs.readdirSync(root).length + 1));
    const program = downloadMise(work);
    const env = environment(work, data);
    const call = (...args) => {
      const result = run(program, args, { env, cwd: work });
      if (result.status !== 0) throw new Error(`mise ${args[0]} failed: ${result.stderr}`);
      return result.stdout;
    };
    const registry = new Map(JSON.parse(call('registry', '--json')).map((t) => [t.short, t]));
    const usable = (t) => t?.backends.some((b) => backends.includes(b.split(':')[0]));
    const unknown = tools.filter((t) => !t.github && !t.url && !usable(registry.get(t.name)));
    if (unknown.length) throw new Error(`there is no tool named ${unknown.map((t) => t.name).join(', ')} in the list of mise ${mise.version}`);
    // Everything that runs plugins, compiles or needs a language runtime is off.
    const all = new Set([...registry.values()].flatMap((t) => t.backends.map((b) => b.split(':')[0])));
    env.MISE_DISABLE_BACKENDS = [...all].filter((b) => !backends.includes(b)).join(',');

    fs.mkdirSync(env.MISE_CONFIG_DIR);
    fs.writeFileSync(path.join(env.MISE_CONFIG_DIR, 'config.toml'), configuration(tools));
    const result = run(program, ['install'], { env, cwd: work, stdio: 'inherit' });
    const state = JSON.parse(call('ls', '--json'));
    const failed = tools.filter((t) => !state[key(t)]?.some((v) => v.installed));
    if (failed.length) throw new Error(`could not install the tool ${failed.map(label).join(', ')}, see above`);
    if (result.status !== 0) throw new Error('mise could not install the tools, see above');

    const installed = tools.map((tool) => {
      const { version, install_path: installPath } = state[key(tool)].find((v) => v.installed);
      const dirs = call('bin-paths', key(tool)).split('\n').filter((d) => fs.existsSync(d)).map((d) => fs.realpathSync(d));
      const declared = registry.get(tool.name)?.bins ?? [];
      return { tool, version, ...programsOf(tool, dirs, fs.realpathSync(installPath), declared) };
    });
    clean(data);
    const target = path.join(dir, data);
    fs.mkdirSync(path.dirname(target), { recursive: true, mode: 0o755 });
    fs.renameSync(data, target);
    fs.writeFileSync(plan, JSON.stringify(installed.map((i) => ({ ...i, own: [...i.own] }))));
  } finally {
    fs.rmSync(work, { recursive: true, force: true });
  }
}

// linkAll links the programs of a plan that download has written.
function linkAll(plan) {
  const installed = readJSON(plan).map((i) => ({ ...i, own: new Map(i.own) }));
  const owners = link(installed);
  for (const { tool, version } of installed) {
    const programs = [...owners].filter(([, o]) => o.tool === tool).map(([name]) => name);
    console.log(`Installed ${tool.name} ${tool.url ? tool.url : version}: ${programs.join(', ') || 'no program of its own'}`);
  }
}

// complete asks each program for its bash completion, as most tools for Kubernetes offer one. The
// programs run as the user of the workspace, for a short time and without the build's secret.
function complete() {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ide-tools-'));
  fs.chownSync(home, 1000, 1000);
  fs.mkdirSync(completions, { recursive: true, mode: 0o755 });
  const done = [];
  for (const name of fs.readdirSync(bin)) {
    const file = path.join(bin, name);
    if (!fs.lstatSync(file).isSymbolicLink() || !fs.readlinkSync(file).startsWith(`${root}/`)) continue;
    const result = spawnSync(file, ['completion', 'bash'], {
      cwd: home, env: { PATH: process.env.PATH, HOME: home }, uid: 1000, gid: 1000,
      encoding: 'utf8', maxBuffer: 8 << 20, timeout: 5000, killSignal: 'SIGKILL', stdio: ['ignore', 'pipe', 'ignore'],
    });
    if (result.status !== 0 || !/^\s*complete .*-F/m.test(result.stdout)) continue;
    fs.writeFileSync(path.join(completions, name), result.stdout, { mode: 0o644 });
    done.push(name);
  }
  fs.rmSync(home, { recursive: true, force: true });
  if (done.length) console.log(`Added the bash completion of ${done.join(', ')}`);
}

try {
  const [command, file, dir, plan] = process.argv.slice(2);
  if (command === 'download') download(file, dir, plan);
  else if (command === 'link') linkAll(file);
  else if (command === 'complete') complete();
  else console.log(read(file).length ? 'yes' : 'no');
} catch (e) {
  console.error(`error: ${e.message}`);
  process.exit(1);
}
