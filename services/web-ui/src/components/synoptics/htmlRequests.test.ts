import { describe, expect, it, vi } from 'vitest';
import { historyParams, historyPoints, makeHtmlRequestHandler, pageAlarms, parseTimeArg } from './htmlRequests';
import type { ConsoleAlarm, ItemResult } from '@/api/alarmWorkflow';

const NOW = Date.parse('2026-12-09T12:00:00Z');

function row(over: Partial<ConsoleAlarm>): ConsoleAlarm {
    return {
        id: 1, tag_id: 10, point: '', tag: 'P1', site_id: 1, site: 'S', area_id: 1, area: 'A',
        alarm_type: 'HIGH', severity: 'critical', message: 'Pressione alta', priority: 1,
        state: 'UNACK', core_state: 'UNACK', status: 'ACTIVE', raised_at: '2026-12-09T11:00:00Z',
        response_target_s: 300, overdue: false, comment_required: false, ...over,
    } as ConsoleAlarm;
}

describe('times and history', () => {
    it('reads relative, absolute and unix times', () => {
        expect(parseTimeArg('-8h', NOW)).toBe(NOW - 8 * 3_600_000);
        expect(parseTimeArg('-30m', NOW)).toBe(NOW - 1_800_000);
        expect(parseTimeArg('now', NOW)).toBe(NOW);
        expect(parseTimeArg(undefined, NOW)).toBe(NOW);
        expect(parseTimeArg(1_765_000_000, NOW)).toBe(1_765_000_000_000);
        expect(parseTimeArg(1_765_000_000_000, NOW)).toBe(1_765_000_000_000);
        expect(parseTimeArg('2026-12-01T00:00:00Z', NOW)).toBe(Date.parse('2026-12-01T00:00:00Z'));
        expect(parseTimeArg('ieri', NOW)).toBeNull();
    });

    it('builds the history query and refuses bad options', () => {
        expect(historyParams(5, { from: '-8h', step: '5m', agg: 'max' }, NOW)).toEqual({
            tag_id: 5, start: new Date(NOW - 8 * 3_600_000).toISOString(), end: new Date(NOW).toISOString(), interval: '5m', agg: 'max',
        });
        expect(historyParams(5, undefined, NOW)).toMatchObject({ start: new Date(NOW - 3_600_000).toISOString() });
        expect(historyParams(5, { from: '-1h', to: '-2h' }, NOW)).toBe('from must come before to');
        expect(historyParams(5, { step: '5 minuti' }, NOW)).toMatch(/^step:/);
        expect(historyParams(5, { agg: 'sum' }, NOW)).toMatch(/^agg:/);
        expect(historyParams(5, { from: '-400d' }, NOW)).toMatch(/at most/);
    });

    it('gives points in seconds with quality names', () => {
        expect(historyPoints([
            { timestamp: 1_000_000, value: 3, quality: 0 },
            { timestamp: 2_000_000, value: null, quality: 1 },
            { timestamp: 3_000_000, value: 4, quality: 2 },
        ])).toEqual([{ t: 1000, v: 3, q: 'good' }, { t: 2000, v: null, q: 'uncertain' }, { t: 3000, v: 4, q: 'bad' }]);
    });
});

describe('alarms', () => {
    it('keeps the bound tags, names the property, highest priority first', () => {
        const out = pageAlarms([
            row({ id: 1, tag_id: 10, priority: 3 }),
            row({ id: 2, tag_id: 11, priority: 1, state: 'RTNUN', core_state: 'RTNUN', cleared_at: '2026-12-09T11:30:00Z' }),
            row({ id: 3, tag_id: 99 }),
        ], [{ prop: 'p1', tagId: 10 }, { prop: 'p2', tagId: 11 }]);
        expect(out.map(a => a.id)).toEqual([2, 1]);
        expect(out[0]).toMatchObject({ prop: 'p2', state: 'RTNUN', unacked: true, clearedAt: Date.parse('2026-12-09T11:30:00Z') / 1000 });
        expect(out[1]).toMatchObject({ prop: 'p1', unacked: true, ackedAt: null });
    });
});

describe('the request handler', () => {
    const bindings = [{ prop: 'p1', tagId: 10 }];
    const deps = () => ({
        history: vi.fn(async () => [{ timestamp: 1000, value: 1, quality: 0 }]),
        console: vi.fn(async (tagId: number) => [row({ id: 5, tag_id: tagId })]),
        alarm: vi.fn(async (id: number) => ({ tag_id: id === 5 ? 10 : 99, message: 'Pressione alta', comment_required: false })),
        ack: vi.fn(async (ids: number[]): Promise<{ acknowledged: number; results: ItemResult[] }> => ({ acknowledged: 1, results: [{ id: ids[0], ok: true }] })),
        confirmAck: vi.fn(async () => true),
        acked: vi.fn(),
        now: () => NOW,
    });

    it('acknowledges an alarm of the page after the operator confirms', async () => {
        const d = deps();
        const h = makeHtmlRequestHandler(d);
        await expect(h({ kind: 'ack', bindings, alarmId: 5, comment: ' visto ' })).resolves.toEqual({ ok: true, message: 'acknowledged' });
        expect(d.confirmAck).toHaveBeenCalledWith(10, 'Pressione alta');
        expect(d.ack).toHaveBeenCalledWith([5], 'visto');
        expect(d.acked).toHaveBeenCalled();
    });

    it('refuses an alarm of another tag, a cancel, a missing comment, a server refusal', async () => {
        let d = deps();
        let h = makeHtmlRequestHandler(d);
        await expect(h({ kind: 'ack', bindings, alarmId: 6, comment: '' })).resolves.toMatchObject({ ok: false });
        expect(d.confirmAck).not.toHaveBeenCalled();

        d = deps(); d.confirmAck.mockResolvedValue(false); h = makeHtmlRequestHandler(d);
        await expect(h({ kind: 'ack', bindings, alarmId: 5, comment: '' })).resolves.toEqual({ ok: false, message: 'cancelled by the operator' });
        expect(d.ack).not.toHaveBeenCalled();

        d = deps(); d.alarm.mockResolvedValue({ tag_id: 10, message: 'x', comment_required: true }); h = makeHtmlRequestHandler(d);
        await expect(h({ kind: 'ack', bindings, alarmId: 5, comment: '  ' })).resolves.toMatchObject({ ok: false, message: expect.stringMatching(/comment/) });

        d = deps(); d.ack.mockResolvedValue({ acknowledged: 0, results: [{ id: 5, ok: false, error: 'already acknowledged' }] }); h = makeHtmlRequestHandler(d);
        await expect(h({ kind: 'ack', bindings, alarmId: 5, comment: '' })).resolves.toEqual({ ok: false, message: 'already acknowledged' });
        expect(d.acked).not.toHaveBeenCalled();

        d = deps(); d.ack.mockRejectedValue({ response: { status: 403, data: { error: 'Permission denied' } } }); h = makeHtmlRequestHandler(d);
        await expect(h({ kind: 'ack', bindings, alarmId: 5, comment: '' })).resolves.toEqual({ ok: false, message: 'Permission denied' });
    });

    it('answers history and alarms', async () => {
        const d = deps();
        const h = makeHtmlRequestHandler(d);
        await expect(h({ kind: 'history', binding: bindings[0], options: { from: '-1h' } }))
            .resolves.toEqual({ ok: true, message: '', data: [{ t: 1, v: 1, q: 'good' }] });
        const r = await h({ kind: 'alarms', bindings: [...bindings, { prop: 'p1bis', tagId: 10 }] });
        expect(d.console).toHaveBeenCalledTimes(1);
        expect((r.data as Array<{ id: number; prop: string }>).map(a => [a.id, a.prop])).toEqual([[5, 'p1']]);
        await expect(h({ kind: 'history', binding: bindings[0], options: { step: 'x' } })).resolves.toMatchObject({ ok: false });
    });
});
