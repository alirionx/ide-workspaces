// Image management for admins and image maintainers (FP11-F-02 to FP11-F-07, ADR-0019). Tokens
// are write-only: responses only tell whether pull credentials are set.
import { getJSON, request } from './client';

export type Provider = 'github' | 'gitea';

export interface Access {
  ok: boolean;
  defaultBranch?: string;
  empty?: boolean;
  private?: boolean;
  error?: string;
  details?: string;
  // The missing permission, e.g. "Contents (read and write)" (FP11-F-09).
  permission?: string;
}

export interface BootstrapResult {
  path: string;
  action: 'created' | 'updated' | 'unchanged';
  commit?: string;
  url?: string;
}

export interface ImageRepo {
  name: string;
  provider: Provider;
  url: string;
  branch: string;
  registry: string;
  workflowPath: string;
  pullCredentials: boolean;
  // The templates that use the repository's images.
  templates: string[];
  createdAt?: string;
  access?: Access;
  bootstrap?: BootstrapResult[];
}

// On PATCH, fields left out stay unchanged; name, provider and url only go with POST.
export interface RepoRequest {
  name?: string;
  provider?: Provider;
  url?: string;
  branch?: string;
  token?: string;
  registryUser?: string;
  registryToken?: string;
  pullUser?: string;
  pullToken?: string;
  removePullCredentials?: boolean;
  dryRun?: boolean;
}

export type BuildState = 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled' | 'skipped';

export interface Build {
  id: number;
  number: number;
  state: BuildState;
  event: string;
  title: string;
  commit: string;
  url: string;
  created?: string;
  updated?: string;
}

export interface Builds {
  builds: Build[];
  // True while a build is queued or running: the page polls then.
  running: boolean;
}

export interface Feature {
  id: string;
  options: Record<string, unknown>;
}

// A command-line tool of an image: from the list, from GitHub releases, or from a URL with its
// checksum (FP19-F-01).
export interface Tool {
  name: string;
  version?: string;
  github?: string;
  url?: string;
  sha256?: string;
}

// A tool of the list the web UI ships (FP19-F-08).
export interface ListedTool {
  name: string;
  aliases: string[];
  programs: string[];
  description: string;
}

export interface ImageSummary {
  name: string;
  version?: string;
  description?: string;
  image?: string;
  features: number;
  // <registry>/<name>, without tag.
  reference: string;
  // Why the definition cannot be read, e.g. a file edited by hand.
  error?: string;
  lastBuild?: Build;
}

export interface ImageList {
  images: ImageSummary[];
  registry: string;
  defaultBaseImage: string;
}

export interface Image {
  name: string;
  image: string;
  features: Feature[];
  version: string;
  description: string;
  // VS Code extensions, publisher.name[@version], and default editor settings (FP16-F-01).
  extensions: string[];
  settings: Record<string, unknown>;
  tools: Tool[];
  reference: string;
  path: string;
  // The blob SHA the next change starts from.
  sha?: string;
  content: string;
  // The committed content before a change, for the diff preview (dry run of a save).
  previous?: string;
  commit?: string;
  url?: string;
  // Extensions that Open VSX could not be asked for.
  uncheckedExtensions?: string[];
  // The platform's files that saving brought up to date first (FP16-F-09).
  bootstrap?: BootstrapResult[];
}

// What Open VSX knows about an extension (FP16-F-04).
export interface ExtensionCheck {
  state: 'found' | 'missing' | 'unchecked';
  name?: string;
  publisher?: string;
  verified?: boolean;
  reason?: string;
}

// An extension that a search of Open VSX found (FP16-F-12). All texts come from its publisher.
export interface ExtensionHit {
  id: string;
  name: string;
  description?: string;
  downloads: number;
  verified?: boolean;
}

export interface ExtensionSearch {
  enabled: boolean;
  hits: ExtensionHit[];
}

export interface ImageRequest {
  name?: string;
  image: string;
  features: Feature[];
  version: string;
  description: string;
  extensions: string[];
  settings: Record<string, unknown>;
  tools: Tool[];
  sha?: string;
  dryRun?: boolean;
}

// A Feature of the public catalog (FP-18). All texts come from its publisher.
export interface FeatureHit {
  id: string;
  // The ID with the major version, ready for an image.
  reference: string;
  major: string;
  name: string;
  description?: string;
  publisher?: string;
  documentationURL?: string;
  official?: boolean;
  deprecated?: boolean;
  // What the Feature asks for and workspaces do not have.
  noEffect?: string[];
}

export interface FeatureOption {
  name: string;
  type: 'string' | 'boolean';
  description?: string;
  default: string | boolean;
  // Proposals or, if fixed, the only values allowed.
  values?: string[];
  fixed?: boolean;
}

export interface FeatureInfo extends FeatureHit {
  options: FeatureOption[];
}

export interface FeatureSearch {
  // false: the search is switched off.
  enabled: boolean;
  total: number;
  hits: FeatureHit[];
}

export interface Dispatched {
  runID?: number;
  url?: string;
}

export interface Digest {
  version: string;
  digest: string;
  // <registry>/<name>:<version>@sha256:…, ready for a template.
  image: string;
  imageRepository: string;
}

const enc = encodeURIComponent;
const repoPath = (repo: string) => `/api/image-repos/${enc(repo)}`;
const imagePath = (repo: string, image: string) => `${repoPath(repo)}/images/${enc(image)}`;

export const imagesApi = {
  listRepos: () => getJSON<ImageRepo[]>('/api/image-repos'),
  getRepo: (repo: string) => getJSON<ImageRepo>(repoPath(repo)),
  link: (req: RepoRequest) => request<ImageRepo>('POST', '/api/image-repos', req),
  updateRepo: (repo: string, req: RepoRequest) => request<ImageRepo>('PATCH', repoPath(repo), req),
  unlink: (repo: string) => request<void>('DELETE', repoPath(repo)),

  list: (repo: string) => getJSON<ImageList>(`${repoPath(repo)}/images`),
  get: (repo: string, image: string) => getJSON<Image>(imagePath(repo, image)),
  create: (repo: string, req: ImageRequest) =>
    request<Image>('POST', `${repoPath(repo)}/images`, req),
  save: (repo: string, image: string, req: ImageRequest) =>
    request<Image>('PUT', imagePath(repo, image), req),
  remove: (repo: string, image: string, sha: string) =>
    request<void>('DELETE', `${imagePath(repo, image)}?${new URLSearchParams({ sha }).toString()}`),
  builds: (repo: string, image: string) => getJSON<Builds>(`${imagePath(repo, image)}/builds`),
  rebuild: (repo: string, image: string) =>
    request<Dispatched>('POST', `${imagePath(repo, image)}/builds`),
  tools: () => getJSON<ListedTool[]>('/api/image-tools'),
  searchFeatures: (q: string) =>
    getJSON<FeatureSearch>(`/api/features${q ? `?${new URLSearchParams({ q }).toString()}` : ''}`),
  featureInfo: (id: string) =>
    getJSON<FeatureInfo>(`/api/features/info?${new URLSearchParams({ id }).toString()}`),
  searchExtensions: (q: string) =>
    getJSON<ExtensionSearch>(
      `/api/extensions${q ? `?${new URLSearchParams({ q }).toString()}` : ''}`,
    ),
  checkExtension: (id: string, version: string) =>
    getJSON<ExtensionCheck>(
      `/api/extensions/${enc(id)}${version ? `?${new URLSearchParams({ version }).toString()}` : ''}`,
    ),
  digest: (repo: string, image: string, version: string) =>
    getJSON<Digest>(
      `${imagePath(repo, image)}/digest?${new URLSearchParams({ version }).toString()}`,
    ),
};
