import axios from 'axios';

import api from './client';

/** Backups of the platform's database (docs/deploy/BACKUP.md). Global administrators only. */

export type BackupJobKind = 'scheduled' | 'manual' | 'test' | 'restore';
export type BackupJobStatus = 'running' | 'ok' | 'warning' | 'failed' | 'skipped';

export interface BackupJob {
    id: number;
    kind: BackupJobKind;
    status: BackupJobStatus;
    phase?: string;
    percent: number;
    started_at: string;
    finished_at?: string;
    filename?: string;
    size_bytes?: number;
    message?: string;
    node?: string;
    requested_by?: string;
    report?: {
        seconds: number;
        downtime_seconds?: number;
        previous_database?: string;
        warnings?: string[];
    } | null;
}

export interface PreviousDatabase {
    name: string;
    size_bytes: number;
    replaced_at: string;
}

export interface BackupOverview {
    enabled: boolean;
    schedule: string;
    /** The zone the schedule is read in. */
    timezone: string;
    next_run: string | null;
    /** false on the standby of an HA pair. */
    active: boolean;
    encrypted: boolean;
    offsite: boolean;
    test_schedule: string;
    /** Under way, or the last one since the server started. */
    job: BackupJob | null;
    last_backup: BackupJob | null;
    last_success: BackupJob | null;
    last_test: BackupJob | null;
    last_restore: BackupJob | null;
    previous_databases: PreviousDatabase[];
    free_bytes: number;
    writable: boolean;
}

export interface BackupFile {
    id: number;
    filename: string;
    size_bytes: number;
    encrypted: boolean;
    kind: string;
    node?: string;
    /** On the disk of the server that answers. */
    here: boolean;
    s3_key: string | null;
    created_at: string;
    tested_at?: string;
}

export interface RemoteBackup {
    filename: string;
    size_bytes: number;
    modified_at: string;
    encrypted: boolean;
}

export interface BackupAuditEntry {
    id: number;
    action: string;
    filename: string;
    user_email: string;
    ip_addr: string;
    details: string;
    created_at: string;
}

/** What to restore: a file of the server, one of the S3 storage, or an upload. */
export type RestoreSource = { file: string } | { remote: string } | { upload: string };

/** A file being sent: how far it is, to go on from there. An empty id: not begun. */
export interface BackupUpload {
    id: string;
    chunk: number;
    sent: number;
}

const BASE = '/system/backup';
/** Reading the S3 storage or checking a file takes longer than the usual call. */
const SLOW = { timeout: 60_000 };
const PIECE_TIMEOUT = 5 * 60_000;
/** A connection away for longer than this is for a person to look at. The server keeps what it has for a day. */
const KEEP_TRYING = 30 * 60_000;

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

export const backupApi = {
    overview: async (): Promise<BackupOverview> => (await api.get(`${BASE}/status`, SLOW)).data,
    files: async (): Promise<BackupFile[]> => (await api.get(`${BASE}/catalog`, SLOW)).data ?? [],
    remote: async (): Promise<RemoteBackup[]> => (await api.get(`${BASE}/remote`, SLOW)).data ?? [],
    audit: async (): Promise<BackupAuditEntry[]> => (await api.get(`${BASE}/audit`)).data ?? [],

    run: async (): Promise<BackupJob> => (await api.post(`${BASE}/run?async=1`, null, SLOW)).data,
    test: async (): Promise<BackupJob> => (await api.post(`${BASE}/test?async=1`, null, SLOW)).data,
    /** The server may read the other backups first, to be sure that one is good. */
    remove: async (filename: string): Promise<void> => { await api.delete(`${BASE}/files/${encodeURIComponent(filename)}`, { timeout: PIECE_TIMEOUT }); },

    /** The browser fetches the file by itself: gigabytes do not go through the page's memory. */
    download: async (filename: string): Promise<void> => {
        const { data } = await api.post(`${BASE}/files/${encodeURIComponent(filename)}/link`);
        const a = document.createElement('a');
        a.href = data.url;
        a.download = filename;
        document.body.appendChild(a);
        a.click();
        a.remove();
    },

    /** Tries the S3 storage with settings not saved yet. */
    testS3: async (settings: Record<string, string>): Promise<{ ok: boolean; error?: string; delete_refused?: boolean }> =>
        (await api.post(`${BASE}/s3/test`, settings, SLOW)).data,

    /**
     * Sends a file in pieces and leaves the upload's id in `up`. A piece that
     * fails is sent again from where the server says it is. When this throws,
     * calling it again with the same `up` goes on from there, unless the server
     * refused the file: then `up` is as new.
     */
    upload: async (file: File, up: BackupUpload, onProgress: (percent: number, waiting: boolean) => void, signal: AbortSignal): Promise<void> => {
        if (!up.id) {
            const { data } = await api.post<{ id: string; chunk_bytes: number }>('/system/restore/uploads',
                { filename: file.name, size_bytes: file.size }, { ...SLOW, signal });
            Object.assign(up, { id: data.id, chunk: data.chunk_bytes, sent: 0 });
        }
        const url = `/system/restore/uploads/${up.id}`;
        const percent = (n: number) => Math.min(100, Math.floor((100 * n) / file.size));
        let failures = 0;
        let since = 0;
        while (up.sent < file.size) {
            const from = up.sent;
            try {
                const { data } = await api.put<{ received: number }>(url, file.slice(from, from + up.chunk), {
                    params: { offset: from },
                    headers: { 'Content-Type': 'application/octet-stream' },
                    timeout: PIECE_TIMEOUT,
                    signal,
                    onUploadProgress: (e) => onProgress(percent(from + e.loaded), false),
                });
                up.sent = data.received;
                failures = 0;
            } catch (e) {
                const status = axios.isAxiosError(e) ? e.response?.status : undefined;
                if (status === 401 || status === 403 || status === 404 || status === 413) {
                    void api.delete(url).catch(() => undefined);
                    Object.assign(up, { id: '', chunk: 0, sent: 0 });
                    throw e;
                }
                if (signal.aborted || status === 507) throw e;
                const received = axios.isAxiosError(e) ? (e.response?.data as { received?: number } | undefined)?.received : undefined;
                if (typeof received === 'number') up.sent = received;
                if (up.sent !== from) continue;
                if (!failures++) since = Date.now();
                if (Date.now() - since >= KEEP_TRYING) throw e;
                onProgress(percent(from), true);
                await wait(Math.min(1000 * failures, 15_000));
            }
        }
    },
    cancelUpload: async (id: string): Promise<void> => { await api.delete(`/system/restore/uploads/${id}`); },

    /** identity: the age private key of an encrypted backup. Used once, never stored. */
    restore: async (source: RestoreSource, identity: string): Promise<BackupJob> =>
        (await api.post('/system/restore/start', { ...source, identity }, SLOW)).data,

    /** Deletes the database a restore replaced. */
    dropPrevious: async (name: string): Promise<void> => { await api.delete(`/system/restore/previous/${encodeURIComponent(name)}`, SLOW); },

    /** Makes the services read the database again (after a change by other means). */
    restartServices: async (): Promise<void> => { await api.post('/system/restore/restart', null, SLOW); },
};
