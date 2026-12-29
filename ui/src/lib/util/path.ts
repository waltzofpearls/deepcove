const WINDOWS_DRIVE = /^[A-Za-z]:[\\/]/;
const WINDOWS_ROOT_LENGTH = 3;

// splitPath divides a host path into the directory to list and the leaf prefix to
// filter by, for the host-path autocomplete (see HostPathField). Rules:
//   ""           → { dir: undefined, prefix: '' }   (undefined dir = server default / $HOME)
//   "/a/b/"      → { dir: '/a/b/',   prefix: '' }    (trailing slash: list that dir, no filter)
//   "/a/b/cd"    → { dir: '/a/b',    prefix: 'cd' }  (filter /a/b by 'cd')
//   "/x"         → { dir: '/',       prefix: 'x' }
//   "rel"        → { dir: undefined, prefix: 'rel' } (no slash yet)
export function splitPath(v: string): { dir: string | undefined; prefix: string } {
  if (!v) return { dir: undefined, prefix: '' };
  if (WINDOWS_DRIVE.test(v)) {
    if (v.endsWith('/') || v.endsWith('\\')) return { dir: v, prefix: '' };
    const lastSeparator = Math.max(v.lastIndexOf('/'), v.lastIndexOf('\\'));
    const dirEnd = Math.max(lastSeparator, WINDOWS_ROOT_LENGTH);
    return { dir: v.slice(0, dirEnd), prefix: v.slice(lastSeparator + 1) };
  }
  if (v.endsWith('/')) return { dir: v, prefix: '' };
  const idx = v.lastIndexOf('/');
  if (idx < 0) return { dir: undefined, prefix: v };
  return { dir: v.slice(0, idx) || '/', prefix: v.slice(idx + 1) };
}

// pickerQuery is splitPath for the folder picker's path box, where a leading ~ means home. The server
// lists a relative path from home, so ~/Dev becomes Dev.
export function pickerQuery(typed: string): { dir: string | undefined; prefix: string } {
  if (typed === '~') return splitPath('');
  return splitPath(typed.startsWith('~/') ? typed.slice(2) : typed);
}

// looksLikePath is the cheap client side check on a host folder: absolute, and not something that was
// never a path at all. The server still decides, since only it can tell whether the folder is there.
export function looksLikePath(value: string): boolean {
  const trimmed = value.trim();
  return (trimmed.startsWith('/') || WINDOWS_DRIVE.test(trimmed)) && !trimmed.includes('\0');
}

export function looksLikeGuestPath(value: string): boolean {
  const trimmed = value.trim();
  return trimmed.startsWith('/') && !trimmed.includes('\0');
}

// windowsComparable upper cases path one letter for one, as pathRules on the server does.
function windowsComparable(path: string): string {
  let comparable = '';
  for (const letter of path) {
    const upper = letter.toUpperCase();
    comparable += upper.length === letter.length ? upper : oneLetterUpperCase(letter);
  }
  return comparable;
}

// oneLetterUpperCase maps the Greek letters that toUpperCase turns into two.
function oneLetterUpperCase(letter: string): string {
  const code = letter.codePointAt(0) ?? 0;
  const inBlockOfEight = (start: number) => code >= start && code <= start + 7;
  if (inBlockOfEight(0x1f80) || inBlockOfEight(0x1f90) || inBlockOfEight(0x1fa0)) {
    return String.fromCodePoint(code + 8);
  }
  if (code === 0x1fb3 || code === 0x1fc3 || code === 0x1ff3) return String.fromCodePoint(code + 9);
  return letter;
}

// pathInsideFolder is where path sits inside folder: '' for the folder itself, the rest of the path for
// something inside it, and null for anything outside or not a full path.
// TODO(waltzofpearls, 2026-12-30): remove once no node is older than this release, which reads host_work_dir.
export function pathInsideFolder(folder: string, path: string): string | null {
  if (!looksLikePath(folder) || !looksLikePath(path)) return null;
  const root = cleanPath(folder);
  const target = cleanPath(path);
  if (WINDOWS_DRIVE.test(root)) {
    const comparableRoot = windowsComparable(root);
    const comparableTarget = windowsComparable(target);
    if (comparableTarget === comparableRoot) return '';
    const prefix = comparableRoot.endsWith('\\') ? comparableRoot : comparableRoot + '\\';
    if (!comparableTarget.startsWith(prefix)) return null;
    return target.slice(prefix.length).replaceAll('\\', '/');
  }
  if (target === root) return '';
  const prefix = root === '/' ? '/' : root + '/';
  if (!target.startsWith(prefix)) return null;
  return target.slice(prefix.length);
}

// cleanPath is an absolute path as the server's filepath.Clean saves it, so a typed "/Users/me/Dev/." or
// "/Users/me/code/../Dev/" matches "/Users/me/Dev".
export function cleanPath(path: string): string {
  const trimmed = path.trim();
  const onWindows = WINDOWS_DRIVE.test(trimmed);
  const parts: string[] = [];
  for (const part of onWindows
    ? trimmed.slice(WINDOWS_ROOT_LENGTH).split(/[\\/]/)
    : trimmed.split('/')) {
    if (part === '' || part === '.') continue;
    if (part === '..') parts.pop();
    else parts.push(part);
  }
  if (onWindows) return trimmed.slice(0, WINDOWS_ROOT_LENGTH - 1) + '\\' + parts.join('\\');
  return '/' + parts.join('/');
}

// sessionFolderIn is the folder a session named name gets inside root.
export function sessionFolderIn(root: string, name: string): string {
  const base = cleanPath(root);
  if (WINDOWS_DRIVE.test(base)) {
    return (base.endsWith('\\') ? base : base + '\\') + name.trim().replaceAll('/', '\\');
  }
  return (base === '/' ? '' : base) + '/' + name.trim();
}

export function withTrailingSeparator(path: string): string {
  const onWindows = WINDOWS_DRIVE.test(path + '\\');
  if (path.endsWith('/') || (onWindows && path.endsWith('\\'))) return path;
  return path + (onWindows ? '\\' : '/');
}

export function parentPath(path: string): string {
  if (WINDOWS_DRIVE.test(path)) {
    const trimmed = path.replace(/[\\/]+$/, '');
    const lastSeparator = Math.max(trimmed.lastIndexOf('/'), trimmed.lastIndexOf('\\'));
    if (lastSeparator < WINDOWS_ROOT_LENGTH) return path.slice(0, WINDOWS_ROOT_LENGTH);
    return trimmed.slice(0, lastSeparator);
  }
  return path.replace(/\/+$/, '').replace(/\/[^/]*$/, '') || '/';
}
