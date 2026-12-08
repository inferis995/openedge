// The interview's outbox: answers and evidence are kept on the device until
// the server has them, so an assessor on a tablet in a plant without
// coverage loses nothing — the answers in localStorage, the photos and
// files in IndexedDB. Sent when the network is back, retried with backoff;
// an answer older than the one on the server is not applied there (the
// last answer given wins) and comes back as a conflict.
import type { AnswerInput, SaveResult } from '@/api/assessment';
import { mergePatches, retryDelay } from './assessment';

export interface KV {
    getItem(k: string): string | null;
    setItem(k: string, v: string): void;
    removeItem(k: string): void;
}

function safeStorage(): KV | null {
    try {
        return typeof localStorage !== 'undefined' ? localStorage : null;
    } catch {
        return null;
    }
}

/** HTTP status of a failed request, if it got an answer. */
function statusOf(e: unknown): number | undefined {
    return (e as { response?: { status?: number } })?.response?.status;
}

/** An answer refused for good (it will never be accepted): dropped from the queue. */
function permanent(status: number | undefined): boolean {
    return status !== undefined && status >= 400 && status < 500 && status !== 408 && status !== 429 && status !== 401;
}

export interface QueueEvents {
    onSaved?: (r: SaveResult) => void;
    onDropped?: (e: unknown, patches: AnswerInput[]) => void;
    onChange?: (pending: number, sending: boolean, failing: boolean) => void;
}

export class AnswerQueue {
    private items: AnswerInput[] = [];
    private sending = false;
    private failing = false;
    private attempt = 0;
    private timer: ReturnType<typeof setTimeout> | null = null;
    private readonly key: string;

    constructor(
        org: number,
        id: number,
        private readonly send: (batch: AnswerInput[]) => Promise<SaveResult>,
        private readonly events: QueueEvents = {},
        private readonly store: KV | null = safeStorage(),
        private readonly now: () => Date = () => new Date(),
        private readonly debounceMs = 700,
    ) {
        this.key = `oe.asm.queue.${org}.${id}`;
        try {
            this.items = JSON.parse(this.store?.getItem(this.key) ?? '[]') as AnswerInput[];
        } catch {
            this.items = [];
        }
    }

    get pending(): number {
        return mergePatches(this.items).length;
    }

    /** Patches not yet on the server, merged per answer (to show on screen). */
    get patches(): AnswerInput[] {
        return mergePatches(this.items);
    }

    private persist() {
        try {
            if (this.items.length) this.store?.setItem(this.key, JSON.stringify(this.items));
            else this.store?.removeItem(this.key);
        } catch {
            // Storage full or refused: the queue still lives in memory.
        }
        this.events.onChange?.(this.pending, this.sending, this.failing);
    }

    push(p: AnswerInput) {
        this.items.push({ ...p, client_at: p.client_at ?? this.now().toISOString() });
        this.persist();
        this.schedule(this.debounceMs);
    }

    private schedule(ms: number) {
        if (this.timer) clearTimeout(this.timer);
        this.timer = setTimeout(() => {
            this.timer = null;
            void this.flush();
        }, ms);
    }

    /** Sends what is waiting; resolves when this attempt is over. */
    async flush(): Promise<void> {
        if (this.sending || this.items.length === 0) return;
        if (typeof navigator !== 'undefined' && navigator.onLine === false) {
            this.failing = true;
            this.persist();
            return; // the page flushes again on the "online" event
        }
        const taken = this.items.length;
        const batch = mergePatches(this.items.slice(0, taken)).slice(0, 500);
        this.sending = true;
        this.events.onChange?.(this.pending, true, this.failing);
        try {
            const r = await this.send(batch);
            this.items = this.items.slice(taken);
            this.attempt = 0;
            this.failing = false;
            this.events.onSaved?.(r);
        } catch (e) {
            if (permanent(statusOf(e))) {
                this.items = this.items.slice(taken);
                this.events.onDropped?.(e, batch);
            } else {
                this.failing = true;
                this.schedule(retryDelay(this.attempt++));
            }
        } finally {
            this.sending = false;
            this.persist();
        }
        if (this.items.length && !this.failing) this.schedule(0);
    }

    /** Called when the network comes back. */
    online() {
        this.attempt = 0;
        this.failing = false;
        void this.flush();
    }

    dispose() {
        if (this.timer) clearTimeout(this.timer);
    }
}

// ---- evidence ----------------------------------------------------------------

export interface PendingUpload {
    client_id: string;
    org: number;
    assessment: number;
    framework: string;
    question_id: string;
    zone_id: number;
    name: string;
    type: string;
    note: string;
    blob: Blob;
    added: string;
}

const DB = 'openedge-assessment';
const STORE = 'uploads';

function openDB(): Promise<IDBDatabase | null> {
    return new Promise((resolve) => {
        if (typeof indexedDB === 'undefined') return resolve(null);
        try {
            const req = indexedDB.open(DB, 1);
            req.onupgradeneeded = () => {
                if (!req.result.objectStoreNames.contains(STORE)) req.result.createObjectStore(STORE, { keyPath: 'client_id' });
            };
            req.onsuccess = () => resolve(req.result);
            req.onerror = () => resolve(null);
        } catch {
            resolve(null);
        }
    });
}

function tx<T>(mode: IDBTransactionMode, run: (s: IDBObjectStore) => IDBRequest<T>): Promise<T | null> {
    return openDB().then((db) => new Promise((resolve) => {
        if (!db) return resolve(null);
        const t = db.transaction(STORE, mode);
        const r = run(t.objectStore(STORE));
        r.onsuccess = () => resolve(r.result);
        r.onerror = () => resolve(null);
    }));
}

/** Keeps a file to upload later; false when the browser cannot keep it. */
export async function keepUpload(u: PendingUpload): Promise<boolean> {
    const r = await tx('readwrite', (s) => s.put(u));
    return r !== null;
}

export async function pendingUploads(org: number, assessment: number): Promise<PendingUpload[]> {
    const all = (await tx('readonly', (s) => s.getAll() as IDBRequest<PendingUpload[]>)) ?? [];
    return all.filter((u) => u.org === org && u.assessment === assessment);
}

export async function dropUpload(clientId: string): Promise<void> {
    await tx('readwrite', (s) => s.delete(clientId));
}

/** A client id for an upload: the server stores a file once per id. */
export function newClientId(): string {
    const c = (globalThis as { crypto?: Crypto }).crypto;
    if (c?.randomUUID) return c.randomUUID();
    return `u-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

/**
 * Sends the kept files of an assessment, each with its client id (a retry
 * after a lost answer makes no second copy). Stops at the first network
 * failure; a file refused for good is dropped and reported.
 */
export async function flushUploads(
    org: number,
    assessment: number,
    upload: (form: FormData) => Promise<unknown>,
    onRefused?: (u: PendingUpload, e: unknown) => void,
): Promise<number> {
    let sent = 0;
    for (const u of await pendingUploads(org, assessment)) {
        const form = new FormData();
        form.append('file', new File([u.blob], u.name, { type: u.type }));
        form.append('framework', u.framework);
        form.append('question_id', u.question_id);
        form.append('zone_id', String(u.zone_id));
        form.append('note', u.note);
        form.append('client_id', u.client_id);
        try {
            await upload(form);
            await dropUpload(u.client_id);
            sent++;
        } catch (e) {
            if (permanent(statusOf(e))) {
                await dropUpload(u.client_id);
                onRefused?.(u, e);
                continue;
            }
            break;
        }
    }
    return sent;
}
