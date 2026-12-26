import { describe, expect, it } from 'vitest';
import { buildSrcDoc, bridgePayload, resolveRequest, alarmSignature, extractProps } from './HtmlWidget';
import { valueLabel } from '@/lib/format';
import type { LiveValue } from './SynopticWidget';

// The bridge script as the page gets it, run against a fake window: what it
// posts to the platform is recorded, what the platform posts is delivered.
function loadBridge() {
    const doc = buildSrcDoc('<html><body></body></html>');
    const js = doc.slice(doc.indexOf('<script>') + 8, doc.lastIndexOf('</script>'));
    const sent: Array<Record<string, unknown>> = [];
    let onMessage: ((e: { data: unknown }) => void) | null = null;
    const win: Record<string, unknown> = {
        addEventListener: (_: string, cb: (e: { data: unknown }) => void) => { onMessage = cb; },
        parent: { postMessage: (m: Record<string, unknown>) => sent.push(m) },
    };
    new Function('window', 'Proxy', 'Promise', js)(win, Proxy, Promise);
    const cw = win.cwidget as Record<string, unknown> & {
        on: (p: string, cb: () => void) => void;
        write: (p: string, v: unknown) => Promise<{ ok: boolean; message: string }>;
        release: (p: string) => Promise<{ ok: boolean; message: string }>;
        quality: (p: string) => string | null;
        alarm: (p: string) => string | null;
        text: (p: string) => string | null;
        writable: (p: string) => boolean;
        history: (p: string, o?: unknown) => Promise<unknown>;
        alarms: (p?: string) => Promise<unknown>;
        ack: (id: number, c?: string) => Promise<{ ok: boolean; message: string }>;
    };
    const deliver = (data: unknown) => onMessage?.({ data });
    return { cw, sent, deliver };
}

describe('HTML widget bridge', () => {
    it('announces itself, takes values and per-property states', () => {
        const { cw, sent, deliver } = loadBridge();
        expect(sent[0]).toEqual({ type: 'oe-ready' });
        let fired = 0;
        cw.on('modo', () => { fired++; });
        deliver({ type: 'oe-values', values: { modo: 2 }, meta: { modo: { q: 'uncertain', alarm: 'active', text: 'Comfort', ts: 1 } }, writable: {} });
        expect(cw.modo).toBe(2);
        expect(cw.quality('modo')).toBe('uncertain');
        expect(cw.alarm('modo')).toBe('active');
        expect(cw.text('modo')).toBe('Comfort');
        expect(fired).toBe(1);
        // A change of state alone (acknowledged) is a change too.
        deliver({ type: 'oe-values', values: { modo: 2 }, meta: { modo: { q: 'uncertain', alarm: 'acknowledged', text: 'Comfort', ts: 1 } }, writable: {} });
        expect(fired).toBe(2);
        // Nothing changed: no callback.
        deliver({ type: 'oe-values', values: { modo: 2 }, meta: { modo: { q: 'uncertain', alarm: 'acknowledged', text: 'Comfort', ts: 1 } }, writable: {} });
        expect(fired).toBe(2);
    });

    it('assigning a writable property commands it; any other stays in the page', () => {
        const { cw, sent, deliver } = loadBridge();
        deliver({ type: 'oe-values', values: { setpoint: 19, locale: 1 }, meta: {}, writable: { setpoint: true } });
        cw.locale = 5;
        expect(cw.locale).toBe(5);
        expect(sent.filter(m => m.type === 'oe-command')).toHaveLength(0);
        cw.setpoint = 21;
        const cmd = sent.find(m => m.type === 'oe-command');
        expect(cmd).toMatchObject({ kind: 'write', prop: 'setpoint', value: 21 });
        // The shown value is the plant's, not the one asked for.
        expect(cw.setpoint).toBe(19);
        expect(cw.writable('setpoint')).toBe(true);
        expect(cw.writable('locale')).toBe(false);
    });

    it('write and release answer with the platform result', async () => {
        const { cw, sent, deliver } = loadBridge();
        const p = cw.write('setpoint', 22);
        const cmd = sent.find(m => m.type === 'oe-command') as { id: number };
        deliver({ type: 'oe-command-result', id: cmd.id, ok: false, message: 'cancelled by the operator' });
        await expect(p).resolves.toEqual({ ok: false, message: 'cancelled by the operator' });
        const r = cw.release('setpoint');
        const rel = sent.filter(m => m.type === 'oe-command')[1] as { id: number; kind: string };
        expect(rel.kind).toBe('release');
        deliver({ type: 'oe-command-result', id: rel.id, ok: true, message: 'release sent' });
        await expect(r).resolves.toEqual({ ok: true, message: 'release sent' });
    });

    it('history and alarms give the data or fail with the message', async () => {
        const { cw, sent, deliver } = loadBridge();
        const h = cw.history('pressione1', { from: '-8h', step: '5m' });
        const req = sent.find(m => m.type === 'oe-request') as { id: number; kind: string; args: unknown };
        expect(req).toMatchObject({ kind: 'history', args: { prop: 'pressione1', options: { from: '-8h', step: '5m' } } });
        deliver({ type: 'oe-request-result', id: req.id, ok: true, message: '', data: [{ t: 1, v: 2, q: 'good' }] });
        await expect(h).resolves.toEqual([{ t: 1, v: 2, q: 'good' }]);

        const a = cw.alarms();
        const areq = sent.filter(m => m.type === 'oe-request')[1] as { id: number; args: unknown };
        expect(areq.args).toEqual({ prop: null });
        deliver({ type: 'oe-request-result', id: areq.id, ok: false, message: 'not allowed' });
        await expect(a).rejects.toThrow('not allowed');
    });

    it('ack answers like write, and alarm changes fire the alarms event', async () => {
        const { cw, sent, deliver } = loadBridge();
        let fired = 0;
        cw.on('alarms', () => { fired++; });
        deliver({ type: 'oe-alarms-changed' });
        expect(fired).toBe(1);
        const k = cw.ack(42, 'visto');
        const req = sent.find(m => m.type === 'oe-request') as { id: number; kind: string; args: unknown };
        expect(req).toMatchObject({ kind: 'ack', args: { id: 42, comment: 'visto' } });
        deliver({ type: 'oe-request-result', id: req.id, ok: true, message: 'acknowledged' });
        await expect(k).resolves.toEqual({ ok: true, message: 'acknowledged' });
    });
});

describe('resolveRequest', () => {
    const bindings = [{ prop: 'p1', tagId: 10 }, { prop: 'p2', tagId: 11 }, { prop: 'free', tagId: null }];

    it('reads only bound properties', () => {
        expect(resolveRequest('history', { prop: 'p1', options: { from: '-1h' } }, bindings))
            .toEqual({ kind: 'history', binding: bindings[0], options: { from: '-1h' } });
        expect(resolveRequest('history', { prop: 'free' }, bindings)).toBe('property free is not bound to a tag');
        expect(resolveRequest('history', { prop: 'other' }, bindings)).toBe('property other is not bound to a tag');
        expect(resolveRequest('alarms', { prop: null }, bindings)).toEqual({ kind: 'alarms', bindings: bindings.slice(0, 2) });
        expect(resolveRequest('alarms', { prop: 'p2' }, bindings)).toEqual({ kind: 'alarms', bindings: [bindings[1]] });
    });

    it('ack takes an alarm id; anything else is refused', () => {
        expect(resolveRequest('ack', { id: 7, comment: 'ok' }, bindings))
            .toEqual({ kind: 'ack', bindings: bindings.slice(0, 2), alarmId: 7, comment: 'ok' });
        expect(resolveRequest('ack', { id: 'x' }, bindings)).toBe('x is not an alarm id');
        expect(resolveRequest('write', {}, bindings)).toBe('unknown request write');
    });

    it('the alarm signature follows the bound tags and the revision', () => {
        const s1 = alarmSignature(bindings, new Map([[10, 'ACTIVE'], [99, 'ACTIVE']]), 0);
        expect(alarmSignature(bindings, new Map([[10, 'ACTIVE']]), 0)).toBe(s1);
        expect(alarmSignature(bindings, new Map([[10, 'ACKNOWLEDGED']]), 0)).not.toBe(s1);
        expect(alarmSignature(bindings, new Map([[10, 'ACTIVE']]), 1)).not.toBe(s1);
    });

    it('alarms is not offered as a custom property', () => {
        expect(extractProps("<script>cwidget.on('alarms', f); cwidget.on('p1', g)</script>")).toEqual(['p1']);
    });
});

describe('bridgePayload', () => {
    it('values, quality, alarm, state text and writable per property', () => {
        const live = new Map<number, LiveValue>([
            [1, { value: 2, quality: 0, timestamp: 1_700_000_000_000 }],
            [2, { value: true, quality: 2, timestamp: 1_700_000_005_000 }],
        ]);
        const p = bridgePayload(
            [{ prop: 'modo', tagId: 1, writable: true }, { prop: 'ventilatore', tagId: 2 }, { prop: 'nulla', tagId: null }],
            'ts', live,
            new Map([[2, 'ACKNOWLEDGED']]),
            new Map<number, Record<string, string>>([[1, { '1': 'Off', '2': 'Comfort' }], [2, { '0': 'Fermo', '1': 'In marcia' }]]),
        );
        expect(p.values).toEqual({ modo: 2, ventilatore: true, ts: 1_700_000_005 });
        expect(p.meta.modo).toEqual({ q: 'good', alarm: null, text: 'Comfort', ts: 1_700_000_000 });
        expect(p.meta.ventilatore).toEqual({ q: 'bad', alarm: 'acknowledged', text: 'In marcia', ts: 1_700_000_005 });
        expect(p.writable).toEqual({ modo: true });
    });

    it('valueLabel reads booleans as 0/1', () => {
        expect(valueLabel({ '0': 'Off', '1': 'On' }, false)).toBe('Off');
        expect(valueLabel({ '3': 'Economy' }, 3)).toBe('Economy');
        expect(valueLabel(undefined, 3)).toBeNull();
        expect(valueLabel({ '3': 'x' }, 4)).toBeNull();
    });
});
