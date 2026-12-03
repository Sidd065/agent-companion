import React, { useEffect, useState } from 'react';
import { ImageOff, X } from 'lucide-react';
import { useApp } from '../../state/appStore.js';
import { BlobUrlCache, readRemoteFile, type RemoteChunk } from '../../utils/remoteBlob.js';

/**
 * A picture the user attached to a message, shown in the thread.
 *
 * The picture is kept on the host (the thread only carries a reference to it), so it is fetched over the app's
 * connection and shown from memory. Small in the message; a click shows it large.
 */

const cache = new BlobUrlCache();

export const AttachmentImage: React.FC<{
  hostId: string;
  /** The reference the thread carries, "att:<thread>/<file>". */
  refUri: string;
  name?: string;
}> = ({ hostId, refUri, name }) => {
  const { callHost } = useApp();
  const [url, setUrl] = useState('');
  const [failed, setFailed] = useState(false);
  const [large, setLarge] = useState(false);

  useEffect(() => {
    let gone = false;
    setUrl('');
    setFailed(false);
    cache
      .get(`${hostId}|${refUri}`, async () => {
        const { bytes, mime } = await readRemoteFile((offset, length) =>
          callHost<RemoteChunk>(hostId, 'attachment.read', { ref: refUri, offset, length }),
        );
        return new Blob([bytes], { type: mime || 'image/png' });
      })
      .then((u) => {
        if (!gone) setUrl(u);
      })
      .catch(() => {
        if (!gone) setFailed(true);
      });
    return () => {
      gone = true;
    };
  }, [hostId, refUri, callHost]);

  useEffect(() => {
    if (!large) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        setLarge(false);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [large]);

  const label = name || 'Attached image';

  if (failed) {
    return (
      <span
        data-testid="attachment-image-missing"
        title="This picture could not be loaded from the host"
        className="inline-flex h-[120px] w-[120px] flex-col items-center justify-center gap-1 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-2 text-center text-[10.5px] text-[var(--text-muted)]"
      >
        <ImageOff className="h-4 w-4" />
        <span className="line-clamp-2 break-all">{label}</span>
      </span>
    );
  }

  return (
    <>
      <button
        type="button"
        data-testid="attachment-image"
        data-loaded={url ? '1' : '0'}
        title={label}
        onClick={() => url && setLarge(true)}
        className={`block h-[120px] w-[120px] overflow-hidden rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] ${
          url ? 'cursor-zoom-in' : 'animate-pulse cursor-default'
        }`}
      >
        {/* data-zoomable: "Open picture" in the right-click menu clicks the picture, which opens it large. */}
        {url && <img src={url} alt={label} data-zoomable="1" className="h-full w-full object-cover" draggable={false} />}
      </button>
      {large && url && (
        <div
          data-testid="attachment-image-large"
          role="dialog"
          aria-label={label}
          onClick={() => setLarge(false)}
          className="fixed inset-0 z-[200] flex flex-col items-center justify-center gap-2 bg-black/80 p-6"
        >
          <button
            type="button"
            aria-label="Close"
            onClick={() => setLarge(false)}
            className="absolute right-4 top-4 rounded-full bg-black/60 p-1.5 text-white hover:bg-black/80 cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
          <img
            src={url}
            alt={label}
            onClick={(e) => e.stopPropagation()}
            className="max-h-[85vh] max-w-[92vw] rounded-lg object-contain shadow-2xl"
          />
          <div className="max-w-[92vw] truncate text-xs text-white/80">{label}</div>
        </div>
      )}
    </>
  );
};
