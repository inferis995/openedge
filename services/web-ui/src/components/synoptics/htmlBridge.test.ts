import { describe, expect, it } from 'vitest';
import { buildSrcDoc, bridgePayload, valueLabel } from './HtmlWidget';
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
