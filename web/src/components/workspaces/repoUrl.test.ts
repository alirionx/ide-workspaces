import { describe, expect, it } from 'vitest';
import { dotfilesRule, gitRepoRule } from './repoUrl';

describe('repository URL rules (FP13-F-07)', () => {
  it('accepts an empty value and full https:// URLs', () => {
    expect(dotfilesRule('')).toBe(true);
    expect(dotfilesRule(null)).toBe(true);
    expect(dotfilesRule(' https://github.com/you/dotfiles.git ')).toBe(true);
    expect(gitRepoRule('https://git.example.com:3000/org/repo.git')).toBe(true);
  });

  it('explains that a host alone is not a repository', () => {
    expect(dotfilesRule('github.com')).toContain('https://github.com/you/dotfiles.git');
    expect(dotfilesRule('github.com')).toContain('Git credentials');
    expect(gitRepoRule('http://github.com/org/repo')).toContain(
      'https://github.com/you/project.git',
    );
  });

  it('refuses credentials in the URL', () => {
    expect(gitRepoRule('https://me:token@github.com/org/repo.git')).toContain('store a token');
  });
});
