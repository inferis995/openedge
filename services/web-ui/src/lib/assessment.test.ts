import { describe, expect, it, vi } from 'vitest';
import type { AnswerInput, Framework, Question, SaveResult, Zone } from '@/api/assessment';
import { applyPatch, buildItems, keyAction, mergePatches, nextUnanswered, progress, retryDelay } from './assessment';
import { AnswerQueue, type KV } from './assessmentQueue';

const text = { it: 'x', en: 'x' };
const q = (id: string, domain: string, extra: Partial<Question> = {}): Question => ({
    id, domain, refs: [], weight: 3, answer: 'ynp', text, guidance: text, evidence: text, remediation: text, effort: 'low', cost: 'low', ...extra,
});
const fw = (key: string, questions: Question[], zoneScoped = false): Framework => ({
    key, version: '2026.1', name: text, description: text, zone_scoped: zoneScoped, notes: text, sources: [],
    domains: [{ key: 'b', name: text }, { key: 'a', name: text }], questions,
});
const zone = (id: number, sl: number): Zone => ({ id, name: `Z${id}`, description: '', sl_target: sl, scope: { site_ids: [], area_ids: [], lines: [] } });

describe('interview items', () => {
    it('walks the frameworks, zone-scoped ones zone by zone up to each target level, domains in catalog order', () => {
        const nis = fw('nis2', [q('A1', 'a'), q('B1', 'b')]);
        const iec = fw('iec', [q('SR1', 'a', { sl: 1 }), q('SR1-RE1', 'a', { sl: 2 }), q('SR1-RE2', 'a', { sl: 3 })], true);
        const items = buildItems([nis, iec], [zone(1, 2), zone(2, 3)]);
        expect(items.map((i) => i.key)).toEqual([
            'nis2|B1|0', 'nis2|A1|0',
            'iec|SR1|1', 'iec|SR1-RE1|1',
            'iec|SR1|2', 'iec|SR1-RE1|2', 'iec|SR1-RE2|2',
        ]);
    });

    it('counts progress, skips the skipped when looking for the next one', () => {
        const items = buildItems([fw('f', [q('Q1', 'a'), q('Q2', 'a'), q('M', 'a', { answer: 'maturity' })])], []);
        const answers = {
            'f|Q1|0': { value: 'yes' as const },
            'f|Q2|0': { skipped: true },
            'f|M|0': { value: '' as const, flagged: true },
        };
        expect(progress(items, answers)).toEqual({ done: 1, total: 3, flagged: 1, skipped: 1, pct: 33 });
        expect(nextUnanswered(items, answers, 0)).toBe(2);
        expect(nextUnanswered(items, { ...answers, 'f|M|0': { maturity: 3 } }, 0)).toBe(-1);
    });
});

describe('keyboard', () => {
    const ynp = q('Q', 'a');
    const mat = q('M', 'a', { answer: 'maturity' });
    it('answers with letters, maturity with digits, moves with arrows; leaves fields alone', () => {
        expect(keyAction('y', false, ynp)).toEqual({ kind: 'value', value: 'yes' });
        expect(keyAction('S', false, ynp)).toEqual({ kind: 'value', value: 'yes' });
        expect(keyAction('p', false, ynp)).toEqual({ kind: 'value', value: 'partial' });
        expect(keyAction('n', false, ynp)).toEqual({ kind: 'value', value: 'no' });
        expect(keyAction('x', false, mat)).toEqual({ kind: 'value', value: 'na' });
        expect(keyAction('y', false, mat)).toBeNull();
        expect(keyAction('4', false, mat)).toEqual({ kind: 'maturity', level: 4 });
        expect(keyAction('7', false, mat)).toBeNull();
        expect(keyAction('ArrowRight', false, ynp)).toEqual({ kind: 'next' });
        expect(keyAction('ArrowLeft', false, ynp)).toEqual({ kind: 'prev' });
        expect(keyAction('-', false, ynp)).toEqual({ kind: 'skip' });
        expect(keyAction('f', false, ynp)).toEqual({ kind: 'flag' });
        expect(keyAction('y', true, ynp)).toBeNull();
    });
});

describe('patches', () => {
    it('merges per answer, the later fields winning', () => {
        const a: AnswerInput[] = [
            { framework: 'f', question_id: 'Q', zone_id: 0, value: 'no', client_at: '2026-12-08T10:00:00Z' },
            { framework: 'f', question_id: 'R', zone_id: 0, value: 'yes', client_at: '2026-12-08T10:00:01Z' },
            { framework: 'f', question_id: 'Q', zone_id: 0, notes: 'visto', client_at: '2026-12-08T10:00:02Z' },
            { framework: 'f', question_id: 'Q', zone_id: 0, value: 'partial', client_at: '2026-12-08T10:00:03Z' },
        ];
        expect(mergePatches(a)).toEqual([
            { framework: 'f', question_id: 'R', zone_id: 0, value: 'yes', client_at: '2026-12-08T10:00:01Z' },
            { framework: 'f', question_id: 'Q', zone_id: 0, value: 'partial', notes: 'visto', client_at: '2026-12-08T10:00:03Z' },
        ]);
    });

    it('applies a maturity to a maturity question as its value, and an answer clears skip and carried', () => {
        const mat = q('M', 'a', { answer: 'maturity' });
        expect(applyPatch(mat, undefined, { framework: 'f', question_id: 'M', zone_id: 0, maturity: 4 }).value).toBe('yes');
        expect(applyPatch(mat, undefined, { framework: 'f', question_id: 'M', zone_id: 0, maturity: 2 }).value).toBe('partial');
        expect(applyPatch(mat, { maturity: 2, value: 'partial' }, { framework: 'f', question_id: 'M', zone_id: 0, maturity: -1 }).value).toBe('');
        const r = applyPatch(q('Q', 'a'), { skipped: true, carried: true }, { framework: 'f', question_id: 'Q', zone_id: 0, value: 'no' });
        expect(r.skipped).toBe(false);
        expect(r.carried).toBe(false);
    });

    it('backs off up to a minute', () => {
        expect([0, 1, 2, 10].map(retryDelay)).toEqual([1000, 2000, 4000, 60000]);
    });
});

function memory(): KV & { data: Record<string, string> } {
    const data: Record<string, string> = {};
    return { data, getItem: (k) => data[k] ?? null, setItem: (k, v) => { data[k] = v; }, removeItem: (k) => { delete data[k]; } };
}

const ok: SaveResult = { saved: [], conflicts: [], summary: {} as SaveResult['summary'] };

describe('the outbox', () => {
    it('keeps answers on the device until the server has them, and survives a reload', async () => {
        vi.useFakeTimers();
        const store = memory();
        const send = vi.fn().mockRejectedValueOnce(new Error('Network Error')).mockResolvedValue(ok);
        const q1 = new AnswerQueue(1, 7, send, {}, store, () => new Date('2026-12-08T10:00:00Z'), 10);
        q1.push({ framework: 'f', question_id: 'Q', zone_id: 0, value: 'no' });
        q1.push({ framework: 'f', question_id: 'Q', zone_id: 0, value: 'yes' });
        expect(q1.pending).toBe(1);
        expect(JSON.parse(store.data['oe.asm.queue.1.7'])).toHaveLength(2);
        await vi.advanceTimersByTimeAsync(20);
        expect(send).toHaveBeenCalledTimes(1); // failed: kept, retried later
        expect(q1.pending).toBe(1);
        // The page is reloaded before the retry: a new queue finds the answer.
        q1.dispose();
        const q2 = new AnswerQueue(1, 7, send, {}, store);
        expect(q2.patches).toEqual([{ framework: 'f', question_id: 'Q', zone_id: 0, value: 'yes', client_at: '2026-12-08T10:00:00.000Z' }]);
        await q2.flush();
        expect(send).toHaveBeenLastCalledWith([{ framework: 'f', question_id: 'Q', zone_id: 0, value: 'yes', client_at: '2026-12-08T10:00:00.000Z' }]);
        expect(q2.pending).toBe(0);
        expect(store.data['oe.asm.queue.1.7']).toBeUndefined();
        vi.useRealTimers();
    });

    it('drops an answer the server refuses for good, and reports it', async () => {
        const store = memory();
        const dropped = vi.fn();
        const send = vi.fn().mockRejectedValue(Object.assign(new Error('409'), { response: { status: 409 } }));
        const q = new AnswerQueue(1, 8, send, { onDropped: dropped }, store);
        q.push({ framework: 'f', question_id: 'Q', zone_id: 0, value: 'no' });
        await q.flush();
        expect(dropped).toHaveBeenCalledTimes(1);
        expect(q.pending).toBe(0);
        q.dispose();
    });
});
