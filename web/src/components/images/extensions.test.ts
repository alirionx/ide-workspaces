import { describe, expect, it } from 'vitest';
import {
  extensionErrors,
  maxSettingsLength,
  parseExtension,
  parseSettings,
  settingsError,
  settingsText,
} from './extensions';

describe('extensions and settings of an image (FP16-F-01)', () => {
  it.each([
    ['redhat.vscode-yaml', { id: 'redhat.vscode-yaml', version: '' }],
    [' Vue.volar@3.1.0 ', { id: 'Vue.volar', version: '3.1.0' }],
    ['a.b@1.2.3-rc.1', { id: 'a.b', version: '1.2.3-rc.1' }],
    ['yaml', null],
    ['-a.b', null],
    ['a.b@latest', null],
    ['a.b --force', null],
    ['a.b.c', null],
  ])('reads %s', (text, want) => {
    expect(parseExtension(text)).toEqual(want);
  });

  it('names wrong and repeated entries', () => {
    const errors = extensionErrors(['a.b', '', 'A.B@1.0.0', 'yaml']);
    expect(errors[0]).toBe('');
    expect(errors[1]).toBe('');
    expect(errors[2]).toContain('listed twice');
    expect(errors[3]).toContain('publisher.name');
  });

  it('reads settings with comments', () => {
    expect(parseSettings('  ')).toEqual({});
    expect(parseSettings('{"a": 1, // one\n}')).toEqual({ a: 1 });
    expect(settingsError('{"a"}')).toContain('Not valid JSON');
    expect(settingsError('[1]')).toContain('one JSON object');
    expect(settingsError(JSON.stringify({ a: 'x'.repeat(maxSettingsLength) }))).toContain('32 KiB');
    expect(settingsText({})).toBe('');
    expect(parseSettings(settingsText({ a: { b: 1 } }))).toEqual({ a: { b: 1 } });
  });
});
