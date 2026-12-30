// The link between a template and an image repository (FP11-F-07): workspaces of the template get
// the repository's pull credentials, which a private image needs. Kept free of Vue for tests.
import type { ImageList, ImageRepo } from '../../api/images';

type Repo = Pick<ImageRepo, 'name' | 'registry' | 'pullCredentials'>;

// reposOfImage returns the linked repositories whose registry holds the image, e.g.
// ghcr.io/acme/python:1.0.0 is in the registry ghcr.io/acme. Several GitHub repositories of one
// owner share a registry.
export function reposOfImage<R extends Repo>(image: string, repos: R[]): R[] {
  const img = image.trim().toLowerCase();
  return repos.filter((r) => r.registry !== '' && img.startsWith(`${r.registry.toLowerCase()}/`));
}

// suggestRepo proposes the link for an image: the one repository whose registry holds it, or ''
// if none or several do.
export function suggestRepo(image: string, repos: Repo[]): string {
  const matches = reposOfImage(image, repos);
  return matches.length === 1 ? matches[0]!.name : '';
}

// An image of a repository in the menu of the template dialog.
export interface ImageChoice {
  // <registry>/<name>:<version>; choosing it adds the digest.
  value: string;
  title: string;
  subtitle: string;
  name: string;
  version: string;
  building: boolean;
}

// imageChoices lists the images of a repository in their current version. Images without a readable
// definition are left out.
export function imageChoices(list: ImageList): ImageChoice[] {
  const states: Record<string, string> = {
    queued: 'build is queued',
    running: 'is being built',
    failed: 'last build failed',
    cancelled: 'last build was cancelled',
  };
  return list.images
    .filter((i) => i.version && !i.error)
    .map((i) => ({
      value: `${i.reference}:${i.version}`,
      title: `${i.name} ${i.version}`,
      subtitle: [states[i.lastBuild?.state ?? ''], i.description].filter((s) => s).join(' · '),
      name: i.name,
      version: i.version!,
      building: ['queued', 'running'].includes(i.lastBuild?.state ?? ''),
    }));
}

// linkWarning explains when a template's link likely breaks pulling its image: a private registry
// that is not linked, or a link to a repository of another registry.
export function linkWarning(image: string, linked: string, repos: Repo[]): string {
  if (image.trim() === '' || repos.length === 0) return '';
  const matches = reposOfImage(image, repos);
  if (linked === '') {
    const withCredentials = matches.filter((r) => r.pullCredentials).map((r) => r.name);
    return withCredentials.length
      ? `The image is in the registry of ${withCredentials.join(' and ')}, which has pull credentials. Without the link, workspaces pull it without them and fail if the image is private.`
      : '';
  }
  const repo = repos.find((r) => r.name === linked);
  return repo && !matches.includes(repo)
    ? `The image is not in the registry of ${linked} (${repo.registry}), so its pull credentials will not help.`
    : '';
}
