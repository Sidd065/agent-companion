/**
 * What clicking a link in rendered text does.
 *
 * Agent output is full of links that are not web addresses: `docs/guide.md`,
 * `src/app.ts:42`, `#section`. If the click is left to the browser engine, the
 * app window itself navigates to that "page" and the app is gone until it is
 * restarted. So every link is classified here, and the caller always cancels
 * the default action.
 */
export type LinkAction =
  /** A web or mail address: open in the user's browser or mail client. */
  | { kind: 'external'; url: string }
  /** A file on the host: open it in the Files panel. `line` is 0 when none was given. */
  | { kind: 'file'; path: string; dirPath: string; line: number }
  /** A jump within the same text. */
  | { kind: 'anchor'; id: string }
  /** Nothing safe to do: a relative path with no folder to resolve it in, or an unsupported scheme. */
  | { kind: 'unresolved'; href: string };

function safeDecode(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

function normalizePosix(p: string): string {
  const stack: string[] = [];
  for (const seg of p.split('/')) {
    if (!seg || seg === '.') continue;
    if (seg === '..') stack.pop();
    else stack.push(seg);
  }
  return '/' + stack.join('/');
}

function fileAction(absPath: string, fragment: string): LinkAction {
  let path = normalizePosix(absPath);
  let line = 0;
  const frag = fragment.match(/^L?(\d+)(?:-L?\d+)?$/i);
  if (frag) line = Number(frag[1]) || 0;
  if (line === 0) {
    // "src/app.ts:42" and "src/app.ts:42:7" name a line (and column) in the file.
    const colon = path.match(/^(\/.+?):(\d+)(?::\d+)?$/);
    if (colon) {
      path = colon[1]!;
      line = Number(colon[2]) || 0;
    }
  }
  const slash = path.lastIndexOf('/');
  return { kind: 'file', path, dirPath: slash > 0 ? path.slice(0, slash) : '/', line };
}

/**
 * @param rawHref the link's `href` exactly as written
 * @param baseDir the folder relative paths are resolved in (the thread's working directory), if known
 */
export function routeLink(rawHref: string | null | undefined, baseDir?: string): LinkAction {
  const href = (rawHref ?? '').trim();
  if (!href) return { kind: 'unresolved', href };

  if (/^(https?:\/\/|mailto:)/i.test(href)) return { kind: 'external', url: href };
  if (href.startsWith('#')) return { kind: 'anchor', id: safeDecode(href.slice(1)) };

  const hashIdx = href.indexOf('#');
  const fragment = hashIdx >= 0 ? href.slice(hashIdx + 1) : '';
  const withoutHash = hashIdx >= 0 ? href.slice(0, hashIdx) : href;

  if (/^file:\/\//i.test(withoutHash)) {
    const p = safeDecode(withoutHash.slice('file://'.length));
    return p.startsWith('/') ? fileAction(p, fragment) : { kind: 'unresolved', href };
  }
  // Any other scheme (javascript:, data:, tel:, vscode:, ...) is never followed.
  // "app.ts:42" looks like a scheme but is a file name with a line number.
  const scheme = withoutHash.match(/^([a-z][a-z0-9+.-]*):(.*)$/i);
  if (scheme) {
    const fileWithLine = scheme[1]!.includes('.') && /^\d+(?::\d+)?$/.test(scheme[2]!);
    if (!fileWithLine) return { kind: 'unresolved', href };
  }
  if (withoutHash.startsWith('/')) return fileAction(safeDecode(withoutHash), fragment);
  if (withoutHash.startsWith('~/')) return { kind: 'unresolved', href }; // the host's home is not known here

  const base = (baseDir ?? '').trim();
  if (!base.startsWith('/') || !withoutHash) return { kind: 'unresolved', href };
  return fileAction(`${base}/${safeDecode(withoutHash)}`, fragment);
}
