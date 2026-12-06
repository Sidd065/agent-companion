import React, { useEffect, useState } from 'react';
import { X } from 'lucide-react';
import {
  cancelUploads,
  dismissUploads,
  formatBytes,
  uploadSpeed,
  useLatestUploads,
  type UploadTask,
} from '../../state/uploads.js';

/** How long "Uploaded …" stays when everything arrived. */
export const UPLOAD_DONE_SHOWN_MS = 8_000;

/** What the strip says about a batch; the same words as the phone app's banner. */
export function describeUploads(
  tasks: readonly UploadTask[],
  now = Date.now(),
): {
  title: string;
  detail: string;
  active: boolean;
  percent: number | null;
  state: 'active' | 'done' | 'failed' | 'stopped';
} {
  const running = tasks.find((t) => t.status === 'running');
  const queued = tasks.filter((t) => t.status === 'queued').length;
  const done = tasks.filter((t) => t.status === 'done').length;
  const failed = tasks.filter((t) => t.status === 'failed');
  const cancelled = tasks.some((t) => t.status === 'cancelled');
  const active = !!running || queued > 0;
  const percent =
    running && running.totalBytes > 0 ? Math.min(100, Math.floor((running.doneBytes * 100) / running.totalBytes)) : null;
  let title: string;
  if (running) title = `Uploading ${running.name}` + (percent !== null ? ` · ${percent}%` : '');
  else if (active) title = 'Waiting to upload…';
  else if (failed.length && done) title = `Uploaded ${done} of ${tasks.length} · ${failed.length} failed`;
  else if (failed.length) title = `Upload failed: ${failed[0].name}`;
  else if (cancelled) title = 'Upload stopped' + (done ? ` · ${done} of ${tasks.length} uploaded` : '');
  else if (tasks.length === 1) title = `Uploaded ${tasks[0].name}`;
  else title = `Uploaded ${tasks.length} files`;
  let detail: string;
  if (running) {
    const speed = uploadSpeed(running, now);
    detail = [
      running.totalBytes > 0
        ? `${formatBytes(running.doneBytes)} of ${formatBytes(running.totalBytes)}`
        : `${formatBytes(running.doneBytes)} sent`,
      speed > 0 ? `${formatBytes(speed)}/s` : '',
      tasks.length > 1 ? `file ${tasks.indexOf(running) + 1} of ${tasks.length}` : '',
    ]
      .filter(Boolean)
      .join(' · ');
  } else if (failed.length) {
    detail = failed[0].error || 'Unknown error';
  } else {
    detail = `to ${tasks[0]?.dir ?? ''}`;
  }
  const state = active ? 'active' : failed.length ? 'failed' : cancelled ? 'stopped' : 'done';
  return { title, detail, active, percent: running ? percent : null, state };
}

/**
 * Where the uploads to this computer have got to: the file, a bar, how much of it at what speed, which of how
 * many; at the end what arrived. Shown at the top of the Files panel.
 */
export function UploadStrip({ hostId }: { hostId: string | null | undefined }): React.ReactElement | null {
  const tasks = useLatestUploads(hostId);
  const [now, setNow] = useState(() => Date.now());
  const info = describeUploads(tasks, now);
  const batch = tasks[0]?.batch ?? 0;
  // The speed is worked out again twice a second (the upload itself reports each piece).
  useEffect(() => {
    if (!info.active) return;
    const iv = setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(iv);
  }, [info.active]);
  // Everything arrived: said for a moment, then out of the way. A failure stays until dismissed.
  const allArrived = tasks.length > 0 && info.state === 'done';
  useEffect(() => {
    if (!allArrived) return;
    const t = setTimeout(() => dismissUploads(batch), UPLOAD_DONE_SHOWN_MS);
    return () => clearTimeout(t);
  }, [allArrived, batch]);
  if (!tasks.length) return null;
  const tint =
    info.state === 'failed'
      ? 'bg-[var(--danger)]/10'
      : info.state === 'done'
        ? 'bg-[var(--success)]/10'
        : 'bg-[var(--bg-elevated)]';
  return (
    <div
      data-testid="files-upload-strip"
      data-state={info.state}
      role="status"
      aria-live="polite"
      className={`border-b border-[var(--border)] px-3 py-2 text-xs ${tint}`}
    >
      <div className="flex items-center gap-2">
        <div className="min-w-0 flex-1">
          <div data-testid="files-upload-title" className="truncate text-[var(--text-primary)]" title={info.title}>
            {info.title}
          </div>
          <div
            data-testid="files-upload-detail"
            className="truncate text-[11px] text-[var(--text-muted)]"
            title={info.detail}
          >
            {info.detail}
          </div>
        </div>
        {info.active ? (
          <button
            type="button"
            data-testid="files-upload-cancel"
            onClick={() => cancelUploads(batch)}
            className="shrink-0 rounded px-2 py-0.5 text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            Cancel
          </button>
        ) : (
          <button
            type="button"
            data-testid="files-upload-dismiss"
            onClick={() => dismissUploads(batch)}
            title="Dismiss"
            aria-label="Dismiss"
            className="shrink-0 rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
          >
            <X className="w-3.5 h-3.5" />
          </button>
        )}
      </div>
      {info.active && (
        <div
          data-testid="files-upload-progress"
          role="progressbar"
          aria-label="Upload progress"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={info.percent ?? undefined}
          className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-[var(--bg-base)]"
        >
          <div
            className={`h-full rounded-full bg-[var(--accent)] transition-[width] duration-150 ${info.percent === null ? 'w-1/3 animate-pulse' : ''}`}
            style={info.percent === null ? undefined : { width: `${info.percent}%` }}
          />
        </div>
      )}
    </div>
  );
}
