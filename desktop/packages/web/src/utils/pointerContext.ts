import type { MessagePointerContext } from '../menus/messageMenus.js';
import { selectedTextWithin } from './contextMenu.js';

/** Markdown as it reads, without its marks: for "copy as plain text". Code blocks keep their content. */
export function markdownToPlain(markdown: string): string {
  let inFence = false;
  const out: string[] = [];
  for (const line of markdown.replace(/\r/g, '').split('\n')) {
    if (/^\s*(```|~~~)/.test(line)) {
      inFence = !inFence;
      continue;
    }
    if (inFence) {
      out.push(line);
      continue;
    }
    out.push(
      line
        .replace(/^\s{0,3}#{1,6}\s+/, '')
        .replace(/^(\s*)>\s?/, '$1')
        .replace(/^(\s*)[-*+]\s+(\[[ xX]\]\s+)?/, '$1• ')
        .replace(/!\[([^\]]*)\]\((?:[^()\s]+)(?:\s+"[^"]*")?\)/g, '$1')
        .replace(/\[([^\]]+)\]\((?:[^()\s]+)(?:\s+"[^"]*")?\)/g, '$1')
        .replace(/\*\*([^*]+)\*\*/g, '$1')
        .replace(/(^|[\s(])\*([^*\s][^*]*)\*(?=[\s).,;:!?]|$)/g, '$1$2')
        .replace(/~~([^~]+)~~/g, '$1')
        .replace(/`([^`]+)`/g, '$1'),
    );
  }
  return out.join('\n').replace(/\n{3,}/g, '\n\n').trim();
}

async function imageBytes(img: HTMLImageElement): Promise<{ base64: string; ext: string } | null> {
  try {
    const res = await fetch(img.currentSrc || img.src);
    const blob = await res.blob();
    const buf = new Uint8Array(await blob.arrayBuffer());
    let bin = '';
    for (let i = 0; i < buf.length; i += 0x8000) bin += String.fromCharCode(...buf.subarray(i, i + 0x8000));
    const ext = (blob.type.split('/')[1] || 'png').replace('jpeg', 'jpg').replace(/[^a-z0-9]/gi, '').slice(0, 5) || 'png';
    return { base64: btoa(bin), ext };
  } catch {
    return null;
  }
}

function imageName(img: HTMLImageElement, ext: string): string {
  const remote = img.getAttribute('data-remote-path') || '';
  const fromPath = (remote ? decodeURIComponent(remote) : '').split('/').pop() || '';
  const base = fromPath || img.alt || 'picture';
  return /\.[A-Za-z0-9]{2,5}$/.test(base) ? base : `${base}.${ext}`;
}

/**
 * What lies under a right-click inside a message or any other rendered text: the selection, a link, a code
 * block (or a word in `code` type), a picture.
 */
export function pointerContext(
  target: EventTarget | null,
  within: Element,
  at: { x: number; y: number },
  onSaved?: (path: string) => void,
): MessagePointerContext {
  const el = target instanceof Element ? target : null;
  const ctx: MessagePointerContext = { selection: selectedTextWithin(within) };
  if (!el || !within.contains(el)) return ctx;

  const a = el.closest('a[href]');
  const href = a?.getAttribute('href') || '';
  if (/^(https?:|mailto:)/i.test(href)) ctx.link = href;

  const wrap = el.closest('.code-wrap');
  const encoded = wrap?.querySelector('[data-copy-code]')?.getAttribute('data-copy-code');
  if (encoded) {
    try {
      ctx.code = decodeURIComponent(encoded);
    } catch {
      ctx.code = wrap?.querySelector('code')?.textContent || undefined;
    }
  } else {
    const inline = el.closest('code');
    const text = inline?.textContent?.trim();
    if (text) ctx.code = text;
  }

  const img = el.closest('img');
  if (img instanceof HTMLImageElement && img.complete && img.naturalWidth > 0) {
    const bridge = window.agentcDesktop;
    ctx.image = {
      open: img.hasAttribute('data-zoomable') ? () => img.click() : undefined,
      copy: bridge?.copyImageAt ? () => void bridge.copyImageAt(Math.round(at.x), Math.round(at.y)) : undefined,
      save: bridge?.saveBinaryFile
        ? () =>
            void imageBytes(img).then(async (data) => {
              if (!data) return;
              const res = await bridge.saveBinaryFile({ defaultName: imageName(img, data.ext), base64: data.base64 });
              if (res.saved && res.path) onSaved?.(res.path);
            })
        : undefined,
    };
  }
  return ctx;
}
