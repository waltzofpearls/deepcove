import { describe, it, expect } from 'vitest';
import {
  cleanPath,
  looksLikeGuestPath,
  looksLikePath,
  parentPath,
  pathInsideFolder,
  pickerQuery,
  sessionFolderIn,
  splitPath,
  withTrailingSeparator,
} from './path';

describe('splitPath', () => {
  it.each([
    { input: '', dir: undefined, prefix: '' },
    { input: '/Users/you/', dir: '/Users/you/', prefix: '' },
    { input: '/Users/you/Dev', dir: '/Users/you', prefix: 'Dev' },
    { input: '/x', dir: '/', prefix: 'x' },
    { input: 'rel', dir: undefined, prefix: 'rel' },
  ])('splits "$input"', ({ input, dir, prefix }) => {
    expect(splitPath(input)).toEqual({ dir, prefix });
  });
});

describe('pickerQuery', () => {
  it.each([
    { input: '~', dir: undefined, prefix: '' },
    { input: '~/', dir: undefined, prefix: '' },
    { input: '~/Dev/Pe', dir: 'Dev', prefix: 'Pe' },
    { input: '~/Dev/', dir: 'Dev/', prefix: '' },
    { input: '/Users/you/Dev/Pe', dir: '/Users/you/Dev', prefix: 'Pe' },
    { input: 'Dev/Pe', dir: 'Dev', prefix: 'Pe' },
  ])('splits "$input"', ({ input, dir, prefix }) => {
    expect(pickerQuery(input)).toEqual({ dir, prefix });
  });
});

describe('looksLikePath', () => {
  it('accepts an absolute path', () => {
    expect(looksLikePath('/Users/rollie/Dev')).toBe(true);
    expect(looksLikePath('  /Users/rollie/Dev  ')).toBe(true);
  });

  it('rejects anything that was never a path', () => {
    expect(looksLikePath('')).toBe(false);
    expect(looksLikePath('Dev')).toBe(false);
    expect(looksLikePath('~/Dev')).toBe(false);
    expect(looksLikePath('not a path at all')).toBe(false);
  });
});

describe('pathInsideFolder', () => {
  const cases = [
    { name: 'the folder itself', path: '/Users/me/Dev/', want: '' },
    { name: 'a folder inside', path: '/Users/me/Dev/app', want: 'app' },
    { name: 'deeper inside', path: '/Users/me/Dev/work/app/', want: 'work/app' },
    { name: 'outside', path: '/Users/me/', want: null },
    { name: 'a name that only starts the same', path: '/Users/me/Devtools', want: null },
    { name: 'a dot is the folder itself', path: '/Users/me/Dev/.', want: '' },
    { name: 'a detour through another folder', path: '/Users/me/code/../Dev/app', want: 'app' },
    { name: 'climbing out', path: '/Users/me/Dev/../x', want: null },
    { name: 'a path that is not a full path', path: 'Users/me/Dev/app', want: null },
    { name: 'a relative climb', path: '../Users/me/Dev/app', want: null },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(pathInsideFolder('/Users/me/Dev', tc.path)).toBe(tc.want);
    });
  }

  it('cleans the folder too', () => {
    expect(pathInsideFolder('/Users/me/Dev/.', '/Users/me/Dev/app')).toBe('app');
    expect(pathInsideFolder('/', '/Users')).toBe('Users');
  });
});

describe('cleanPath', () => {
  it.each([
    ['/Users/me/Dev/', '/Users/me/Dev'],
    ['/Users/me/Dev', '/Users/me/Dev'],
    ['/', '/'],
    ['/Users/me/Dev/.', '/Users/me/Dev'],
    ['/Users/me/code/../Dev', '/Users/me/Dev'],
    ['//Users//me', '/Users/me'],
    ['/..', '/'],
  ])('%s becomes %s', (path, want) => {
    expect(cleanPath(path)).toBe(want);
  });
});

describe('sessionFolderIn', () => {
  it.each([
    ['/Users/me/Dev', 'test123', '/Users/me/Dev/test123'],
    ['/Users/me/Dev/', 'test123', '/Users/me/Dev/test123'],
    ['/Users/me/Dev', ' org/repo ', '/Users/me/Dev/org/repo'],
    ['/', 'test123', '/test123'],
  ])('%s and %s give %s', (root, name, want) => {
    expect(sessionFolderIn(root, name)).toBe(want);
  });
});

describe('windows paths', () => {
  it.each([
    ['C:\\Users\\me\\', { dir: 'C:\\Users\\me\\', prefix: '' }],
    ['C:\\Users\\me\\De', { dir: 'C:\\Users\\me', prefix: 'De' }],
    ['C:\\Us', { dir: 'C:\\', prefix: 'Us' }],
    ['C:/Users/me/De', { dir: 'C:/Users/me', prefix: 'De' }],
    ['C:', { dir: undefined, prefix: 'C:' }],
  ])('splitPath of %s', (typed, want) => {
    expect(splitPath(typed)).toEqual(want);
  });

  it.each([
    ['C:\\Users\\me\\Dev', true],
    ['d:/data', true],
    ['  C:\\Users\\me  ', true],
    ['C:', false],
    ['C:Users', false],
    ['\\\\server\\share', false],
  ])('looksLikePath of %s is %s', (typed, want) => {
    expect(looksLikePath(typed)).toBe(want);
  });

  it.each([
    ['/workspace', true],
    ['C:\\workspace', false],
    ['workspace', false],
  ])('looksLikeGuestPath of %s is %s', (typed, want) => {
    expect(looksLikeGuestPath(typed)).toBe(want);
  });

  it.each([
    ['C:\\Users\\me\\Dev\\', 'C:\\Users\\me\\Dev'],
    ['C:/Users/me/code/../Dev/.', 'C:\\Users\\me\\Dev'],
    ['C:\\', 'C:\\'],
    ['C:\\..', 'C:\\'],
  ])('cleanPath of %s is %s', (typed, want) => {
    expect(cleanPath(typed)).toBe(want);
  });

  it.each([
    { name: 'the folder itself', path: 'C:\\Users\\me\\Dev\\', want: '' },
    { name: 'a folder inside', path: 'C:\\Users\\me\\Dev\\app', want: 'app' },
    {
      name: 'deeper inside, as a path the VM understands',
      path: 'C:\\Users\\me\\Dev\\work\\app',
      want: 'work/app',
    },
    { name: 'the same folder in another case', path: 'c:\\users\\ME\\dev\\App', want: 'App' },
    { name: 'outside', path: 'C:\\Users\\me', want: null },
    { name: 'a name that only starts the same', path: 'C:\\Users\\me\\Devtools', want: null },
    { name: 'another drive', path: 'D:\\Users\\me\\Dev\\app', want: null },
    { name: 'climbing out', path: 'C:\\Users\\me\\Dev\\..\\x', want: null },
  ])('pathInsideFolder: $name', ({ path, want }) => {
    expect(pathInsideFolder('C:\\Users\\me\\Dev', path)).toBe(want);
  });

  it.each([
    ['C:\\Users\\kim\\code', 'C:\\Users\\\u212Aim\\code\\App', null],
    ['C:\\Users\\stra\u00DFe\\code', 'C:\\USERS\\STRA\u00DFE\\CODE\\App', 'App'],
    ['C:\\Users\\ilk\\code', 'C:\\Users\\\u0130lk\\code\\App', null],
    ['C:\\Users\\\u1FB3\\code', 'C:\\Users\\\u1FBC\\code\\App', 'App'],
    ['C:\\Users\\\u1F80\\code', 'C:\\Users\\\u1F88\\code\\App', 'App'],
    ['C:\\Users\\\u1FF3\\code', 'C:\\Users\\\u1FFC\\code\\App', 'App'],
  ])('pathInsideFolder compares %s and %s the way Windows does', (root, path, want) => {
    expect(pathInsideFolder(root, path)).toBe(want);
  });

  it("keeps the whole name when lowercasing changes a letter's length", () => {
    expect(pathInsideFolder('C:\\Users\\\u0130\\code', 'C:\\Users\\\u0130\\code\\App')).toBe('App');
  });

  it.each([
    ['C:\\Users\\me\\Dev', 'test123', 'C:\\Users\\me\\Dev\\test123'],
    ['C:\\Users\\me\\Dev\\', ' org/repo ', 'C:\\Users\\me\\Dev\\org\\repo'],
    ['C:\\', 'test123', 'C:\\test123'],
  ])('sessionFolderIn of %s and %s is %s', (root, name, want) => {
    expect(sessionFolderIn(root, name)).toBe(want);
  });
});

describe('withTrailingSeparator', () => {
  it.each([
    ['/Users/me', '/Users/me/'],
    ['/Users/me/', '/Users/me/'],
    ['/', '/'],
    ['/home/ana/code\\', '/home/ana/code\\/'],
    ['C:\\Users\\me', 'C:\\Users\\me\\'],
    ['C:\\Users\\me\\', 'C:\\Users\\me\\'],
    ['C:\\', 'C:\\'],
    ['C:', 'C:\\'],
    ['C:/Users/me', 'C:/Users/me\\'],
  ])('%s becomes %s', (path, want) => {
    expect(withTrailingSeparator(path)).toBe(want);
  });
});

describe('parentPath', () => {
  it.each([
    ['/Users/me/Dev/new-session', '/Users/me/Dev'],
    ['/Users/me/Dev/', '/Users/me'],
    ['/Users', '/'],
    ['/', '/'],
    ['C:\\Users\\me\\Dev\\new-session', 'C:\\Users\\me\\Dev'],
    ['C:\\Users\\me\\Dev\\', 'C:\\Users\\me'],
    ['C:/Users/me/Dev', 'C:/Users/me'],
    ['C:\\Users', 'C:\\'],
    ['C:\\', 'C:\\'],
  ])('the parent of %s is %s', (path, want) => {
    expect(parentPath(path)).toBe(want);
  });
});
