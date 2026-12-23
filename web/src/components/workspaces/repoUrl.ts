// Checks of the repository URL fields (Git repository, dotfiles repository): a full https:// URL
// without credentials, as the server requires (FP13-F-07). The token for the URL's host comes
// from the user's Git credentials, which are stored per host, not per repository.

export const gitRepoPlaceholder = 'https://github.com/you/project.git';
export const dotfilesPlaceholder = 'https://github.com/you/dotfiles.git';

function repoUrlRule(example: string): (v: string | null) => true | string {
  return (v) => {
    const value = (v ?? '').trim();
    if (value === '') return true;
    const url = URL.canParse(value) ? new URL(value) : null;
    if (!url || url.protocol !== 'https:' || url.hostname === '') {
      return `Enter the full repository URL, e.g. ${example}. The token for its host comes from your Git credentials.`;
    }
    if (url.username !== '' || url.password !== '') {
      return 'Leave credentials out of the URL; store a token for the host under Git credentials instead.';
    }
    return true;
  };
}

export const gitRepoRule = repoUrlRule(gitRepoPlaceholder);
export const dotfilesRule = repoUrlRule(dotfilesPlaceholder);
