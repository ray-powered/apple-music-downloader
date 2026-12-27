// Focused modals and live activity bar for Apple Music Cloud Library:
// - CloudUploadDialog: local file or downloaded record confirmation with on-demand duplicate prompt & editable metadata
// - CloudTransferDialog: album/playlist cross-region transfer excluding source account with progressive disclosure
// - CloudTracksDialog: uploaded track list + full 14-field partial-PATCH metadata editor
// - CloudActivityStrip: compact active upload/transfer progress strip (replaces explicit Queue tab)
import { html, useState, useRef, useEffect, useCallback } from '../ui/preact.js';
import { useMountedRef } from '../ui/hooks.js';
import { useApp, Button, Icon, Segmented, Notice, SkeletonRows } from '../ui/components.js';
import { Dialog } from '../ui/dialogs.js';
import { onStatusReconnect } from '../ui/system-status.js';
import { accountLabel } from '../lib/accounts.js';
import {
  eligibleCloudTargets,
  summarizeCloudPreview,
  diffCloudTrackEdit,
  planCloudLocalUpload,
  sha256Hex,
  collectPickedAudioFiles,
  collectDroppedAudioEntries,
  MAX_CLOUD_UPLOAD_FILES,
  MAX_CLOUD_COVER_BYTES,
} from '../lib/cloud-library.js';
import { bytes, trackLength } from '../lib/format.js';
import {
  listCloudLibraryJobs, cancelCloudLibraryJob, retryCloudLibraryJob, deleteCloudLibraryJob,
  listCloudLibraryTracks, editCloudLibraryTracks, deleteCloudLibraryTracks,
  previewCloudLibraryTransfer, createCloudLibraryTransfer, createCloudLibraryUpload,
  checkCloudLibraryUpload, uploadCloudLibraryFile, uploadCloudLibraryBatch,
} from '../api.js';

const QUALITY = [{ value: 'strict_aac', label: 'AAC 256' }, { value: 'lossless_alac', label: 'ALAC' }];
const LOCAL = [{ value: 'temp_only', label: 'Temp only' }, { value: 'keep_local', label: 'Keep in library' }];
const RATING_OPTS = [0, 1, 2, 3, 4, 5].map((n) => ({ value: String(n), label: n === 0 ? '—' : `${n}★` }));
const COMP_OPTS = [{ value: 'false', label: 'No' }, { value: 'true', label: 'Yes' }];

function ErrorMessage({ error }) {
  return error ? html`<${Notice} role="danger" icon="circle-x">${error.message}</${Notice}>` : null;
}

function TargetAccountRow({ label = 'Target account', accounts, value, onChange, disabled }) {
  if (!accounts.length) return null;
  if (accounts.length === 1) {
    return html`<div class="cloud-row">
      <span class="apple-bulk-note">${label}</span>
      <strong>${accountLabel(accounts[0]) || accounts[0].id}</strong>
    </div>`;
  }
  return html`<label class="cloud-row">${label}
    <select class="select" aria-label=${label} value=${value} disabled=${disabled} onChange=${(e) => onChange(e.currentTarget.value)}>
      ${accounts.map((a) => html`<option key=${a.id} value=${a.id} disabled=${a.pending}>${accountLabel(a) || a.id}</option>`)}
    </select>
  </label>`;
}

function MetadataFields({ draft, onChange, includeRating = false }) {
  const set = (key) => (e) => onChange({ ...draft, [key]: e.currentTarget.value });
  return html`<div class="cloud-meta-grid">
    <label class="cloud-field cloud-span2"><span>Title</span>
      <input class="field-input" aria-label="Title" value=${draft.title || ''} onInput=${set('title')} />
    </label>
    <label class="cloud-field"><span>Artist</span>
      <input class="field-input" aria-label="Artist" value=${draft.artist || ''} onInput=${set('artist')} />
    </label>
    <label class="cloud-field"><span>Album artist</span>
      <input class="field-input" aria-label="Album artist" value=${draft.album_artist || ''} onInput=${set('album_artist')} />
    </label>
    <label class="cloud-field"><span>Album</span>
      <input class="field-input" aria-label="Album" value=${draft.album || ''} onInput=${set('album')} />
    </label>
    <label class="cloud-field"><span>Genre</span>
      <input class="field-input" aria-label="Genre" value=${draft.genre || ''} onInput=${set('genre')} />
    </label>
    <label class="cloud-field"><span>Year</span>
      <input class="field-input" aria-label="Year" value=${draft.year || ''} onInput=${set('year')} />
    </label>
    <div class="cloud-field"><span>Track</span>
      <div class="cloud-pair">
        <input class="field-input" aria-label="Track number" placeholder="#" value=${draft.track_number || ''} onInput=${set('track_number')} />
        <span>/</span>
        <input class="field-input" aria-label="Track count" value=${draft.track_count || ''} onInput=${set('track_count')} />
      </div>
    </div>
    <div class="cloud-field"><span>Disc</span>
      <div class="cloud-pair">
        <input class="field-input" aria-label="Disc number" placeholder="#" value=${draft.disc_number || ''} onInput=${set('disc_number')} />
        <span>/</span>
        <input class="field-input" aria-label="Disc count" value=${draft.disc_count || ''} onInput=${set('disc_count')} />
      </div>
    </div>
    <label class="cloud-field"><span>Composer</span>
      <input class="field-input" aria-label="Composer" value=${draft.composer || ''} onInput=${set('composer')} />
    </label>
    <div class="cloud-meta-toggles cloud-span2">
      ${includeRating && html`<div class="cloud-field"><span>Rating</span>
        <${Segmented} size="sm" label="Rating" options=${RATING_OPTS} value=${String(draft.ratingStars || 0)}
          onChange=${(v) => onChange({ ...draft, ratingStars: Number(v) })} />
      </div>`}
      <div class="cloud-field"><span>Compilation</span>
        <${Segmented} size="sm" label="Compilation" options=${COMP_OPTS} value=${String(Boolean(draft.compilation))}
          onChange=${(v) => onChange({ ...draft, compilation: v === 'true' })} />
      </div>
    </div>
    <label class="cloud-field cloud-span2"><span>Comment</span>
      <input class="field-input" aria-label="Comment" value=${draft.comment || ''} onInput=${set('comment')} />
    </label>
  </div>`;
}

function emptyTrackMeta(file) {
  return {
    title: file ? file.name.replace(/\.[^.]+$/, '') : '',
    artist: '', album: '', album_artist: '', genre: '', composer: '', comment: '',
    year: '', track_number: '', track_count: '', disc_number: '', disc_count: '', compilation: false,
  };
}

function emptyAlbumMeta() {
  return {
    album: '', artist: '', album_artist: '', genre: '', composer: '', comment: '', year: '', compilation: '',
  };
}

function AlbumMetadataFields({ draft, onChange }) {
  const set = (key) => (e) => onChange({ ...draft, [key]: e.currentTarget.value });
  const compOpts = [{ value: '', label: '—' }, { value: 'false', label: 'No' }, { value: 'true', label: 'Yes' }];
  return html`<div class="cloud-meta-grid">
    <label class="cloud-field"><span>Album</span>
      <input class="field-input" aria-label="Album" value=${draft.album || ''} onInput=${set('album')} />
    </label>
    <label class="cloud-field"><span>Genre</span>
      <input class="field-input" aria-label="Genre" value=${draft.genre || ''} onInput=${set('genre')} />
    </label>
    <label class="cloud-field"><span>Artist</span>
      <input class="field-input" aria-label="Artist" value=${draft.artist || ''} onInput=${set('artist')} />
    </label>
    <label class="cloud-field"><span>Album artist</span>
      <input class="field-input" aria-label="Album artist" value=${draft.album_artist || ''} onInput=${set('album_artist')} />
    </label>
    <label class="cloud-field"><span>Year</span>
      <input class="field-input" aria-label="Year" value=${draft.year || ''} onInput=${set('year')} />
    </label>
    <label class="cloud-field"><span>Composer</span>
      <input class="field-input" aria-label="Composer" value=${draft.composer || ''} onInput=${set('composer')} />
    </label>
    <div class="cloud-meta-toggles cloud-span2">
      <div class="cloud-field"><span>Compilation</span>
        <${Segmented} size="sm" label="Compilation" options=${compOpts} value=${draft.compilation || ''}
          onChange=${(v) => onChange({ ...draft, compilation: v })} />
      </div>
    </div>
    <label class="cloud-field cloud-span2"><span>Comment</span>
      <input class="field-input" aria-label="Comment" value=${draft.comment || ''} onInput=${set('comment')} />
    </label>
  </div>`;
}

// ---------------------------------------------------------------------------
// 1. Local upload modal (files/folder drop + album batch + local record)
// ---------------------------------------------------------------------------

// Resolve a missing initial account once. Subsequent library redirects must
// never move an open draft to another account.
function useCloudTarget(accounts, initialId, onClose) {
  const [picked, select] = useState(initialId);
  const id = picked || initialId || accounts[0]?.id;
  const target = accounts.find((a) => a.id === id);
  useEffect(() => {
    if (!target) onClose();
    else if (!picked && initialId) select(initialId);
  }, [Boolean(target), picked, initialId]);
  return { id, select, valid: Boolean(target), writable: Boolean(target && !target.pending) };
}

export function CloudUploadDialog({ accounts, initialId, record = null, initialFile = null, onClose, onStarted }) {
  const app = useApp();
  // A prefilled draft already has a target. Only an empty picker can wait for the library account.
  const initialTarget = initialId || (record || initialFile ? accounts[0]?.id : '');
  const { id, select, valid, writable } = useCloudTarget(accounts, initialTarget, onClose);
  const [entries, setEntries] = useState(() =>
    initialFile ? [{ key: `f-0-${initialFile.name}`, file: initialFile, digest: '', meta: emptyTrackMeta(initialFile), dirty: false }] : [],
  );
  const [folderName, setFolderName] = useState('');
  const [artwork, setArtwork] = useState(null); // { file, fallback }
  const [showMeta, setShowMeta] = useState(false);
  const [albumMeta, setAlbumMeta] = useState(emptyAlbumMeta);
  const [editingKey, setEditingKey] = useState('');
  const [viewingTracks, setViewingTracks] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const [scanning, setScanning] = useState(false);
  const [scanNote, setScanNote] = useState('');
  const [check, setCheck] = useState({ loading: false, data: null, error: null });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const seq = useRef(0);
  const idCounter = useRef(1);
  const fileInput = useRef(null);
  const folderInput = useRef(null);
  const coverInput = useRef(null);

  // Automatically hash & check cloud ledger for duplicates on target/source change.
  const entrySig = entries.map((e) => e.key).join('|');
  useEffect(() => {
    const current = ++seq.current;
    if (!writable || (!record && entries.length === 0)) {
      setCheck({ loading: false, data: null, error: null });
      return;
    }
    setCheck({ loading: true, data: null, error: null });
    (async () => {
      try {
        let body;
        if (record) {
          body = { account_id: id, library: { kind: record.kind, id: record.id } };
        } else {
          const digests = [];
          for (const e of entries) {
            if (!e.digest) e.digest = await sha256Hex(e.file);
            digests.push(e.digest);
          }
          body = { account_id: id, file_sha256: digests };
        }
        const data = await checkCloudLibraryUpload(body);
        if (current === seq.current) setCheck({ loading: false, data, error: null });
      } catch (err) {
        if (current === seq.current) setCheck({ loading: false, data: null, error: err });
      }
    })();
  }, [id, writable, record?.kind, record?.id, entrySig]);

  if (!valid) return null;

  const ingestCollected = (collected, replace = false) => {
    const notes = [];
    if (collected.skipped > 0) notes.push(`Skipped ${collected.skipped} unsupported or oversized files.`);
    if (collected.truncated) notes.push(`Showing the first ${MAX_CLOUD_UPLOAD_FILES} tracks from this selection.`);
    setScanNote(notes.join(' · '));
    if (!collected.files.length) {
      setError(new Error('No supported M4A, MP3 or FLAC files found.'));
      return;
    }
    select((current) => current || id);
    setError(null);
    setEntries((prev) => {
      const base = replace ? [] : prev;
      const seen = new Set(base.map((x) => `${x.file.name}:${x.file.size}:${x.file.lastModified}`));
      const next = [...base];
      for (const f of collected.files) {
        const fp = `${f.name}:${f.size}:${f.lastModified}`;
        if (seen.has(fp) || next.length >= MAX_CLOUD_UPLOAD_FILES) continue;
        seen.add(fp);
        next.push({ key: `f-${idCounter.current++}-${f.name}`, file: f, digest: '', meta: emptyTrackMeta(f), dirty: false });
      }
      return next;
    });
    if (collected.folderName && (replace || !folderName)) setFolderName(collected.folderName);
    if (collected.folderCover && (!artwork || artwork.fallback)) {
      setArtwork({ file: collected.folderCover, fallback: true });
    }
    if (replace) {
      setShowMeta(false);
      setEditingKey('');
      setAlbumMeta(emptyAlbumMeta());
    }
  };

  const onFilesPicked = (replace) => (e) => {
    const collected = collectPickedAudioFiles(e.currentTarget.files);
    e.currentTarget.value = '';
    if (!collected.files.length && !collected.skipped) return;
    ingestCollected(collected, replace);
  };

  const onDrop = async (e) => {
    e.preventDefault();
    e.stopPropagation();
    setDragOver(false);
    if (record || busy) return;
    setScanning(true);
    try {
      const collected = await collectDroppedAudioEntries(e.dataTransfer);
      ingestCollected(collected, false);
    } finally {
      setScanning(false);
    }
  };

  const chooseCover = (e) => {
    const next = e.currentTarget.files?.[0];
    e.currentTarget.value = '';
    if (!next) return;
    if (!/\.(jpe?g|png)$/i.test(next.name) || !next.size || next.size > MAX_CLOUD_COVER_BYTES) {
      setError(new Error('Choose a JPEG or PNG image up to 32 MiB.'));
      return;
    }
    setError(null);
    setArtwork({ file: next, fallback: false });
  };

  const clearEntries = () => {
    setEntries([]);
    setFolderName('');
    setArtwork(null);
    setShowMeta(false);
    setAlbumMeta(emptyAlbumMeta());
    setEditingKey('');
    setScanNote('');
    setError(null);
  };

  const removeEntry = (key) => {
    const next = entries.filter((x) => x.key !== key);
    setEntries(next);
    if (next.length <= 1) setAlbumMeta(emptyAlbumMeta());
    if (editingKey === key) setEditingKey('');
  };

  const dupSet = new Set((check.data?.duplicates || []).map((d) => String(d.key || '').toLowerCase()));
  const dups = check.data?.duplicates?.length || 0;
  const total = check.data?.total || 0;
  const multi = Boolean(record || entries.length > 1);
  const partialDups = Boolean(multi && dups > 0 && dups < total);
  const totalBytes = entries.reduce((sum, x) => sum + (x.file.size || 0), 0);
  const batchTitle = albumMeta.album.trim() || folderName || entries[0]?.meta?.title || entries[0]?.file?.name || 'Upload';

  const canSubmit = writable && !busy && !check.loading && !scanning && (Boolean(record) || entries.length > 0);
  const submit = async (allowDuplicate) => {
    if (!canSubmit) return;
    select(id);
    setBusy(true);
    setError(null);
    try {
      if (record) {
        await createCloudLibraryUpload({ account_id: id, library: { kind: record.kind, id: record.id }, allow_duplicate: allowDuplicate });
        app.toast?.({ message: `Uploading “${record.name}” to cloud` });
      } else {
        const plan = planCloudLocalUpload({ accountId: id, entries, dupSet, partialDups, allowDuplicate, albumMeta, folderName, artwork });
        if (plan.mode === 'file') await uploadCloudLibraryFile(plan.payload);
        else await uploadCloudLibraryBatch(plan.payload);
        app.toast?.({ message: plan.toast });
      }
      onStarted?.();
      onClose();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  if (viewingTracks) {
    return html`<${CloudTracksDialog}
      accounts=${accounts}
      initialId=${id}
      onAccountChange=${select}
      onBack=${() => setViewingTracks(false)}
      onClose=${onClose}
    />`;
  }

  const editingItem = editingKey ? entries.find((x) => x.key === editingKey) : null;
  if (editingItem) {
    return html`<${Dialog} name="cloud-upload" className="sheet cloud-dialog" labelledBy="cloud-upload-edit-title" onClose=${onClose}>
      <div class="sheet-head">
        <div class="cloud-row" style="gap:6px">
          <${Button} variant="ghost" icon="chevron-left" aria-label="Back" onClick=${() => setEditingKey('')} />
          <h2 id="cloud-upload-edit-title" class="card-title apple-bulk-title">Edit track metadata</h2>
        </div>
        <${Button} variant="ghost" icon="x" aria-label="Close" onClick=${onClose} />
      </div>
      <div class="cloud-content">
        <${MetadataFields} draft=${editingItem.meta} onChange=${(meta) => setEntries((prev) => prev.map((x) => (x.key === editingItem.key ? { ...x, meta, dirty: true } : x)))} />
      </div>
      <div class="apple-bulk-foot">
        <${Button} variant="primary" disabled=${!String(editingItem.meta.title || '').trim()} onClick=${() => setEditingKey('')}>Done</${Button}>
      </div>
    </${Dialog}>`;
  }

  return html`<${Dialog} name="cloud-upload" className=${`sheet cloud-dialog${dragOver ? ' cloud-drag-over' : ''}`} labelledBy="cloud-upload-title" onClose=${onClose}>
    <div
      class="cloud-drop-shell"
      onDragOver=${(e) => { if (!record) { e.preventDefault(); setDragOver(true); } }}
      onDragLeave=${(e) => { if (!e.currentTarget.contains(e.relatedTarget)) setDragOver(false); }}
      onDrop=${onDrop}
    >
      <div class="sheet-head">
        <h2 id="cloud-upload-title" class="card-title apple-bulk-title">Upload to cloud</h2>
        <${Button} variant="ghost" icon="x" aria-label="Close" onClick=${onClose} />
      </div>
      <${TargetAccountRow} accounts=${accounts} value=${id} onChange=${select} disabled=${busy} />
      <div class="cloud-content">
        ${!record && html`<input ref=${fileInput} hidden type="file" multiple accept=".m4a,.mp3,.flac" onChange=${onFilesPicked(false)} />
          <input ref=${folderInput} hidden type="file" webkitdirectory multiple onChange=${onFilesPicked(false)} />
          <input ref=${coverInput} hidden type="file" accept=".jpg,.jpeg,.png" onChange=${chooseCover} />`}
        ${record
          ? html`<div class="cloud-source-strip">
              <${Icon} name="music" />
              <div class="cloud-info">
                <strong class="cloud-truncate">${record.name}</strong>
                <span class="apple-bulk-note">Local library ${record.kind === 'playlists' ? 'playlist' : 'album'}</span>
              </div>
            </div>`
          : scanning
            ? html`<p class="apple-bulk-note">Reading audio files…</p>`
            : entries.length === 0
              ? html`<div class=${`cloud-dropzone${dragOver ? ' is-over' : ''}`}>
                  <${Icon} name="upload" />
                  <strong>Drop audio files or an album folder</strong>
                  <span class="apple-bulk-note">M4A, MP3 or FLAC · up to 200 MiB per track</span>
                  <div class="cloud-drop-actions">
                    <${Button} size="sm" icon="upload" onClick=${() => fileInput.current?.click()}>Choose files</${Button}>
                    <${Button} size="sm" icon="folder" onClick=${() => folderInput.current?.click()}>Choose folder</${Button}>
                  </div>
                </div>`
              : entries.length === 1
                ? html`<div class="cloud-source-strip">
                    <${Icon} name="music" />
                    <div class="cloud-info">
                      <strong class="cloud-truncate">${entries[0].meta.title || entries[0].file.name}</strong>
                      <span class="apple-bulk-note">${bytes(entries[0].file.size)}${artwork ? ` · Cover: ${artwork.file.name}` : ''}</span>
                    </div>
                    <${Button} size="sm" variant="ghost" disabled=${busy} onClick=${clearEntries}>Clear</${Button}>
                  </div>`
                : html`<div class="cloud-source-strip">
                    <${Icon} name="music" />
                    <div class="cloud-info">
                      <strong class="cloud-truncate">${batchTitle}</strong>
                      <span class="apple-bulk-note">${entries.length} tracks · ${bytes(totalBytes)}${artwork ? ` · Cover: ${artwork.file.name}` : ''}</span>
                    </div>
                    <${Button} size="sm" variant="ghost" disabled=${busy} onClick=${clearEntries}>Clear</${Button}>
                  </div>`}
        ${check.loading && html`<p class="apple-bulk-note">Checking cloud library…</p>`}
        ${!check.loading && dups > 0 && html`<${Notice} role="warning">
          ${multi
            ? (dups >= total ? 'All tracks are already in this account’s cloud library.' : `${dups} ${dups === 1 ? 'track is' : 'tracks are'} already in this account’s cloud library.`)
            : 'This track is already in this account’s cloud library.'}
        </${Notice}>`}
        ${scanNote && html`<p class="apple-bulk-note">${scanNote}</p>`}
        <${ErrorMessage} error=${error || check.error} />
        ${!record && entries.length > 0 && html`<div class="cloud-row" style="justify-content:flex-start;flex-wrap:wrap">
            <${Button} size="sm" icon="image" disabled=${busy} onClick=${() => coverInput.current?.click()}>Replace cover</${Button}>
            <${Button} size="sm" icon="plus" disabled=${busy} onClick=${() => fileInput.current?.click()}>Add files</${Button}>
            <${Button} size="sm" icon=${showMeta ? 'chevron-up' : 'chevron-down'} disabled=${busy} onClick=${() => setShowMeta((v) => !v)}>
              ${entries.length > 1 ? 'Edit album info' : 'Edit metadata'}
            </${Button}>
          </div>
          ${showMeta && (entries.length === 1
            ? html`<${MetadataFields} draft=${entries[0].meta} onChange=${(meta) => setEntries((prev) => [{ ...prev[0], meta, dirty: true }])} />`
            : html`<${AlbumMetadataFields} draft=${albumMeta} onChange=${setAlbumMeta} />`)}
          ${entries.length > 1 && html`<div class="cloud-batch-list">
            ${entries.map((entry, idx) => {
              const isDup = dupSet.has((entry.digest || '').toLowerCase());
              return html`<div class="cloud-item" key=${entry.key}>
                <div class="cloud-row">
                  <span class="mono apple-bulk-note">${String(idx + 1).padStart(2, '0')}</span>
                  <div class="cloud-info">
                    <strong class="cloud-truncate" title=${entry.meta.title || entry.file.name}>${entry.meta.title || entry.file.name}</strong>
                    <span class="apple-bulk-note cloud-truncate">${bytes(entry.file.size)}</span>
                  </div>
                  ${isDup && html`<span class="badge" data-role="warning"><span class="badge-label">In cloud</span></span>`}
                  <${Button} size="sm" variant="ghost" disabled=${busy} onClick=${() => setEditingKey(entry.key)}>Edit</${Button}>
                  <${Button} size="sm" variant="ghost" icon="x" aria-label="Remove" disabled=${busy} onClick=${() => removeEntry(entry.key)} />
                </div>
              </div>`;
            })}
          </div>`}`}
      </div>
      <div class="apple-bulk-foot cloud-upload-foot">
        <${Button} icon="music" disabled=${busy} onClick=${() => setViewingTracks(true)}>Uploaded</${Button}>
        <div class="cloud-foot-actions">
          <${Button} variant="ghost" disabled=${busy} onClick=${onClose}>Cancel</${Button}>
          ${partialDups
            ? html`<${Button} disabled=${!canSubmit} onClick=${() => submit(true)}>Re-upload all</${Button}>
              <${Button} variant="primary" disabled=${!canSubmit} onClick=${() => submit(false)}>Upload remaining (${total - dups})</${Button}>`
            : dups > 0
              ? html`<${Button} variant="primary" disabled=${!canSubmit} onClick=${() => submit(true)}>${busy ? 'Uploading…' : 'Upload anyway'}</${Button}>`
              : html`<${Button} variant="primary" disabled=${!canSubmit} onClick=${() => submit(false)}>
                  ${busy ? 'Uploading…' : (!record && entries.length > 1 ? `Upload ${entries.length} tracks` : 'Upload')}
                </${Button}>`}
        </div>
      </div>
    </div>
  </${Dialog}>`;
}

// ---------------------------------------------------------------------------
// 2. Cross-region transfer modal (context-bound, excludes source, progressive)
// ---------------------------------------------------------------------------

export function CloudTransferDialog({ accounts, source, onClose, onStarted }) {
  const app = useApp();
  const offline = Boolean(app?.conn && app.conn.state === 'offline');
  const targets = eligibleCloudTargets(accounts, source?.accountId);
  const [id, setId] = useState(() => targets[0]?.id || '');
  const [quality, setQuality] = useState('strict_aac');
  const [localCopy, setLocalCopy] = useState('temp_only');
  const [playlist, setPlaylist] = useState('');
  const [state, setState] = useState({
    checking: true, preview: null, previewKey: '', targetKey: '', error: null, uploadEligible: false, hadActionable: false,
  });
  const [busy, setBusy] = useState(false);
  const seq = useRef(0);
  const submitting = useRef(false);
  const live = useMountedRef();

  const valid = targets.some((a) => a.id === id);
  useEffect(() => {
    if (!valid) onClose();
  }, [valid]);

  const runPreview = useCallback(async (targetId, url, q, lc) => {
    if (!targetId || !url || submitting.current) return;
    const tKey = `${targetId}|${url}`;
    const key = `${tKey}|${q}|${lc}`;
    const current = ++seq.current;
    setState((prev) => {
      const sameTarget = prev.targetKey === tKey;
      return {
        checking: true,
        preview: sameTarget ? prev.preview : null,
        previewKey: sameTarget ? prev.previewKey : '',
        targetKey: tKey,
        error: null,
        uploadEligible: sameTarget ? prev.uploadEligible : false,
        hadActionable: sameTarget ? prev.hadActionable : false,
      };
    });
    try {
      const preview = await previewCloudLibraryTransfer({
        account_id: targetId, url, quality: q, local_copy: lc,
      });
      if (!live.current || current !== seq.current) return;
      const sum = summarizeCloudPreview(preview);
      setState((prev) => {
        const sameTarget = prev.targetKey === tKey;
        const hasSource = Boolean(preview?.source_account_id);
        const uploadEligible = hasSource && (
          sum.showUploadOptions || (sameTarget && prev.uploadEligible && (q !== 'strict_aac' || lc !== 'temp_only'))
        );
        return {
          checking: false,
          preview,
          previewKey: key,
          targetKey: tKey,
          error: null,
          uploadEligible,
          hadActionable: sum.canStart,
        };
      });
    } catch (error) {
      if (live.current && current === seq.current) {
        setState((prev) => ({ ...prev, checking: false, preview: null, previewKey: '', targetKey: tKey, error }));
      }
    }
  }, []);

  useEffect(() => {
    if (valid && !submitting.current) runPreview(id, source?.url, quality, localCopy);
  }, [id, valid, source?.url, quality, localCopy, runPreview]);

  if (!valid) return null;

  const targetKey = `${id}|${source?.url || ''}`;
  const reqKey = `${targetKey}|${quality}|${localCopy}`;
  const previewMatches = Boolean(
    !state.checking && !state.error && state.preview &&
    state.previewKey === reqKey && (!state.preview.account_id || state.preview.account_id === id),
  );
  const activePreview = previewMatches ? state.preview : null;
  const targetAcc = targets.find((a) => a.id === id);
  const targetRegion = (activePreview?.target_storefront || targetAcc?.region || '').toUpperCase();
  const sourceRegion = (activePreview?.source_storefront || source?.storefront || '').toUpperCase();
  const summary = summarizeCloudPreview(activePreview);
  const canSubmit = previewMatches && summary.canStart && !offline;
  const isPlaylist = source?.kind === 'playlists';
  const showUploadControls = state.targetKey === targetKey && (state.uploadEligible || (previewMatches && summary.showUploadOptions));
  const showPlaylistInput = isPlaylist && (canSubmit || (state.checking && state.targetKey === targetKey && state.hadActionable));

  let verdict = '';
  if (activePreview) {
    const s = activePreview.summary || {};
    if (summary.missingSource) {
      verdict = s.upload > 0
        ? `No active ${sourceRegion} account to download restricted tracks.`
        : `No active ${sourceRegion ? `${sourceRegion} ` : ''}account serves the source storefront. Transfer cannot start.`;
    } else if (summary.allCatalog) {
      verdict = s.catalog_add === 1
        ? `This track is in ${targetRegion} and can be added directly.`
        : `All ${s.catalog_add} tracks are in ${targetRegion} and can be added directly.`;
    } else if (summary.allUpload) {
      verdict = `Restricted in ${targetRegion}; will download ${s.upload} from ${sourceRegion} and upload.`;
    } else if (s.catalog_add > 0 && s.upload > 0) {
      verdict = `${s.catalog_add} in ${targetRegion}; ${s.upload} restricted and will download & upload.`;
    } else if (s.reuse_existing > 0) {
      verdict = `All tracks are already uploaded to ${targetRegion}.`;
    } else {
      verdict = `No transferable tracks found for ${targetRegion}.`;
    }
  }

  const submitLabel = summary.allCatalog
    ? `Add to ${targetRegion} library`
    : summary.allUpload
      ? 'Download & upload'
      : 'Start transfer';

  const submit = async () => {
    if (submitting.current || busy || !valid || !canSubmit) return;
    submitting.current = true;
    setBusy(true);
    try {
      await createCloudLibraryTransfer({
        account_id: id,
        url: source.url,
        quality,
        local_copy: localCopy,
        ...(isPlaylist && playlist.trim() ? { create_playlist_name: playlist.trim() } : {}),
      });
      if (!live.current) return;
      app.toast?.({ message: `Transferring “${source.title || activePreview?.title}” to ${targetRegion}` });
      onStarted?.();
      onClose();
    } catch (error) {
      if (live.current) setState((prev) => ({ ...prev, error }));
    } finally {
      submitting.current = false;
      if (live.current) setBusy(false);
    }
  };

  return html`<${Dialog} name="cloud-transfer" className="sheet cloud-dialog" labelledBy="cloud-transfer-title" onClose=${onClose}>
    <div class="sheet-head">
      <h2 id="cloud-transfer-title" class="card-title apple-bulk-title">Transfer to another account</h2>
      <${Button} variant="ghost" icon="x" aria-label="Close" onClick=${onClose} />
    </div>
    <div class="cloud-source-strip">
      <${Icon} name="music" />
      <div class="cloud-info">
        <strong class="cloud-truncate">${source.title}</strong>
        ${source.artist && html`<span class="apple-bulk-note cloud-truncate">${source.artist}</span>`}
      </div>
      ${sourceRegion && html`<span class="mono">From ${sourceRegion}</span>`}
    </div>
    <${TargetAccountRow} accounts=${targets} value=${id} onChange=${(v) => { if (!busy && !submitting.current) setId(v); }} disabled=${busy} />
    <div class="cloud-content">
      ${state.checking
        ? html`<p class="apple-bulk-note">Checking availability in ${targetRegion || 'target region'}…</p>`
        : state.error
          ? html`<${ErrorMessage} error=${state.error} />
              <div><${Button} size="sm" disabled=${busy} onClick=${() => runPreview(id, source?.url, quality, localCopy)}>Retry</${Button}></div>`
          : activePreview && html`<div class="apple-bulk-stats">
              <div class="cloud-verdict">${verdict}</div>
              ${summary.rows.length > 1 && summary.rows.map((r) => html`<div key=${r.key} class="apple-bulk-row">${r.label}<span class="mono">${r.count}</span></div>`)}
            </div>`}
      ${showUploadControls && html`<div class="cloud-row">Upload quality
          <${Segmented} size="sm" label="Upload quality" options=${QUALITY} value=${quality} onChange=${(v) => { if (!busy && !submitting.current) setQuality(v); }} />
        </div>
        <div class="cloud-warning" aria-hidden=${quality !== 'lossless_alac'}>
          <div><${Notice} role="warning">Some Apple Music clients may not play uploaded ALAC files.</${Notice}></div>
        </div>
        <div class="cloud-row">Local files
          <${Segmented} size="sm" label="Local files" options=${LOCAL} value=${localCopy} onChange=${(v) => { if (!busy && !submitting.current) setLocalCopy(v); }} />
        </div>`}
      ${showPlaylistInput && html`<input class="field-input" aria-label="New playlist name (optional)"
        placeholder="New playlist name (optional)" disabled=${busy} value=${playlist} onInput=${(e) => setPlaylist(e.currentTarget.value)} />`}
    </div>
    <div class="apple-bulk-foot">
      <${Button} variant="ghost" disabled=${busy} onClick=${onClose}>Cancel</${Button}>
      <${Button} variant="primary" disabled=${busy || state.checking || !canSubmit} onClick=${submit}>
        ${busy ? 'Starting…' : submitLabel}
      </${Button}>
    </div>
  </${Dialog}>`;
}

// ---------------------------------------------------------------------------
// 3. Uploaded tracks manager + full 14-field partial-PATCH metadata editor
// ---------------------------------------------------------------------------

export function CloudTracksDialog({ accounts, initialId, onAccountChange, onBack, onClose }) {
  const { id, select, valid, writable } = useCloudTarget(accounts, initialId, onClose);
  const switchAccount = (next) => {
    select(next);
    onAccountChange?.(next);
  };
  const [state, setState] = useState({ rows: null, error: null });
  const [editing, setEditing] = useState(null); // { orig, draft }
  const [deletingId, setDeletingId] = useState(0);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState(null);
  const loadSeq = useRef(0);
  const live = useMountedRef();

  const load = useCallback(async () => {
    if (!valid) return;
    const current = ++loadSeq.current;
    setState({ rows: null, error: null });
    try {
      const res = await listCloudLibraryTracks(id, true);
      if (!live.current || current !== loadSeq.current) return;
      setState({ rows: res.tracks || [], error: null });
    } catch (error) {
      if (!live.current || current !== loadSeq.current) return;
      setState({ rows: [], error });
    }
  }, [id, valid]);

  useEffect(() => {
    setEditing(null);
    setDeletingId(0);
    setFailure(null);
    load();
  }, [load]);

  if (!valid) return null;

  const openEdit = (t) => {
    switchAccount(id);
    setFailure(null);
    setDeletingId(0);
    setEditing({
      orig: t,
      draft: {
        title: t.title || '', artist: t.artist || '', album: t.album || '', album_artist: t.album_artist || '',
        genre: t.genre || '', composer: t.composer || '', comment: t.comment || '',
        year: t.year ? String(t.year) : '',
        track_number: t.track_number ? String(t.track_number) : '',
        track_count: t.track_count ? String(t.track_count) : '',
        disc_number: t.disc_number ? String(t.disc_number) : '',
        disc_count: t.disc_count ? String(t.disc_count) : '',
        compilation: Boolean(t.compilation),
        ratingStars: Math.min(5, Math.floor((t.rating || 0) / 20)),
      },
    });
  };

  const saveEdit = async () => {
    if (!editing || busy) return;
    const { edit, changed } = diffCloudTrackEdit(editing.orig, editing.draft);
    if (!changed) {
      setEditing(null);
      return;
    }
    setBusy(true);
    setFailure(null);
    try {
      await editCloudLibraryTracks({ account_id: id, edits: [edit] });
      if (!live.current) return;
      setEditing(null);
      await load();
    } catch (err) {
      if (live.current) setFailure(err);
    } finally {
      if (live.current) setBusy(false);
    }
  };

  const confirmDelete = async (cloudId) => {
    if (busy) return;
    setBusy(true);
    setFailure(null);
    try {
      await deleteCloudLibraryTracks({ account_id: id, cloud_ids: [cloudId], mode: 'everywhere' });
      if (!live.current) return;
      setDeletingId(0);
      await load();
    } catch (err) {
      if (live.current) setFailure(err);
    } finally {
      if (live.current) setBusy(false);
    }
  };

  if (editing) {
    const { changed } = diffCloudTrackEdit(editing.orig, editing.draft);
    const titleOK = Boolean(String(editing.draft.title || '').trim());
    return html`<${Dialog} name="cloud-tracks" className="sheet cloud-dialog" labelledBy="cloud-edit-title" onClose=${onClose}>
      <div class="sheet-head">
        <div class="cloud-row" style="gap:6px">
          <${Button} variant="ghost" icon="chevron-left" aria-label="Back" onClick=${() => setEditing(null)} />
          <h2 id="cloud-edit-title" class="card-title apple-bulk-title">Edit track metadata</h2>
        </div>
        <${Button} variant="ghost" icon="x" aria-label="Close" onClick=${onClose} />
      </div>
      <div class="cloud-content">
        <${ErrorMessage} error=${failure} />
        <${MetadataFields} draft=${editing.draft} onChange=${(draft) => setEditing({ ...editing, draft })} includeRating=${true} />
      </div>
      <div class="apple-bulk-foot">
        <${Button} variant="ghost" disabled=${busy} onClick=${() => setEditing(null)}>Cancel</${Button}>
        <${Button} variant="primary" disabled=${busy || !titleOK || !changed} onClick=${saveEdit}>Save</${Button}>
      </div>
    </${Dialog}>`;
  }

  return html`<${Dialog} name="cloud-tracks" className="sheet cloud-dialog" labelledBy="cloud-tracks-title" onClose=${onClose}>
    <div class="sheet-head">
      <div class="cloud-row" style="gap:6px">
        ${onBack && html`<${Button} variant="ghost" icon="chevron-left" aria-label="Back" onClick=${onBack} />`}
        <h2 id="cloud-tracks-title" class="card-title apple-bulk-title">Uploaded tracks</h2>
      </div>
      <${Button} variant="ghost" icon="x" aria-label="Close" onClick=${onClose} />
    </div>
    ${accounts.length > 1 && html`<${TargetAccountRow} label="Account" accounts=${accounts} value=${id} onChange=${switchAccount} disabled=${busy} />`}
    <div class="cloud-content">
      <${ErrorMessage} error=${state.error || failure} />
      ${!state.error && state.rows === null && html`<${SkeletonRows} n=${3} kind="track" />`}
      ${state.rows?.length === 0 && html`<p class="quiet-note">No uploaded tracks yet</p>`}
      ${state.rows?.map((t) => {
        const deleting = deletingId === t.cloud_id;
        const detail = [t.artist, t.album, t.format?.toUpperCase(), trackLength(t.duration_ms)].filter(Boolean).join(' · ');
        return html`<div class="cloud-item" key=${t.cloud_id}>
          <div class="cloud-row">
            <div class="cloud-info">
              <strong class="cloud-truncate" title=${t.title}>${t.title}</strong>
              <span class="apple-bulk-note cloud-truncate" title=${detail}>${deleting ? 'Remove from all devices?' : detail}</span>
            </div>
            ${deleting
              ? html`<${Button} size="sm" variant="danger" disabled=${busy} onClick=${() => confirmDelete(t.cloud_id)}>Confirm delete</${Button}>
                <${Button} size="sm" variant="ghost" disabled=${busy} onClick=${() => setDeletingId(0)}>Cancel</${Button}>`
              : html`<${Button} size="sm" disabled=${busy || !writable} onClick=${() => openEdit(t)}>Edit</${Button}>
                <${Button} size="sm" variant="ghost" disabled=${busy || !writable} onClick=${() => { switchAccount(id); setDeletingId(t.cloud_id); }}>Delete</${Button}>`}
          </div>
        </div>`;
      })}
    </div>
  </${Dialog}>`;
}

// ---------------------------------------------------------------------------
// 4. Compact active cloud activity bar (replaces Queue tab)
// ---------------------------------------------------------------------------

export function CloudActivityStrip({ accounts, trigger = 0 }) {
  const { subscribeFeed, epoch, toast } = useApp();
  const [active, setActive] = useState(null);
  const [failed, setFailed] = useState(null);
  const [busy, setBusy] = useState(false);
  const seenRef = useRef(new Set());
  const dismissedRef = useRef(new Set());

  const refresh = useCallback(async () => {
    if (!accounts?.length) {
      setActive(null);
      setFailed(null);
      return;
    }
    try {
      const page = await listCloudLibraryJobs({ limit: 30 });
      const jobs = page.jobs || [];
      const running = jobs.find((j) => j.status === 'running') || jobs.find((j) => j.status === 'queued') || null;
      const byId = new Map(jobs.map((j) => [j.id, j]));
      let nextFailed = null;
      for (const prevId of seenRef.current) {
        const cur = byId.get(prevId);
        if (!cur) continue;
        if (cur.status === 'completed') {
          const msg = cur.kind === 'transfer'
            ? `Transferred “${cur.title}” to ${(cur.target_storefront || '').toUpperCase()}`
            : `Uploaded “${cur.title}” to cloud`;
          toast?.({ message: msg, role: 'success' });
        } else if (cur.status === 'failed' && !dismissedRef.current.has(cur.id)) {
          nextFailed = cur;
        }
      }
      seenRef.current = new Set(jobs.filter((j) => j.status === 'running' || j.status === 'queued').map((j) => j.id));
      setActive(running);
      setFailed((prev) => nextFailed || (prev && byId.get(prev.id)?.status === 'failed' && !dismissedRef.current.has(prev.id) ? byId.get(prev.id) : null));
    } catch {
      // Background strip stays quiet on transient errors.
    }
  }, [accounts?.length, toast]);

  useEffect(() => {
    refresh();
    const off = subscribeFeed?.((batch) => {
      if (batch.some((m) => m.type === 'state_invalidated' && m.invalidation?.domain === 'cloud_library')) refresh();
    });
    const offReconnect = onStatusReconnect(refresh);
    return () => {
      off?.();
      offReconnect();
    };
  }, [refresh, subscribeFeed, epoch, trigger]);

  const job = active || failed;
  if (!job) return null;

  const isFailed = !active && Boolean(failed);
  const act = async (fn) => {
    setBusy(true);
    try {
      await fn(job.id);
      await refresh();
    } finally {
      setBusy(false);
    }
  };
  const dismiss = async () => {
    dismissedRef.current.add(job.id);
    setFailed(null);
    try { await deleteCloudLibraryJob(job.id); } catch { /* best effort */ }
  };

  const statusText = isFailed
    ? (job.error || 'Cloud task failed')
    : job.status === 'queued'
      ? 'Queued for cloud'
      : job.kind === 'transfer'
        ? `To ${(job.target_storefront || '').toUpperCase()} · ${job.completed_items}/${job.total_items}`
        : `Uploading · ${job.completed_items}/${job.total_items}`;

  return html`<div class="card cloud-active-bar" data-section="cloud-activity">
    <div class="card-body cloud-row">
      <${Icon} name=${isFailed ? 'circle-x' : 'upload'} />
      <div class="cloud-info">
        <strong class="cloud-truncate">${job.title}</strong>
        <span class="apple-bulk-note cloud-truncate" data-role=${isFailed ? 'danger' : undefined}>${statusText}</span>
      </div>
      ${isFailed
        ? html`<${Button} size="sm" disabled=${busy} onClick=${() => act(retryCloudLibraryJob)}>Retry</${Button}>
          <${Button} size="sm" variant="ghost" icon="x" aria-label="Dismiss" disabled=${busy} onClick=${dismiss} />`
        : html`<${Button} size="sm" variant="ghost" disabled=${busy} onClick=${() => act(cancelCloudLibraryJob)}>Cancel</${Button}>`}
    </div>
  </div>`;
}
