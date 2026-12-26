import { renderHook } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';

import i18n from '@/i18n';
import { useRunText } from './useRunText';

const info = {
    name: (id: number | null | undefined) => ({ 3: 'Flow', 11: 'Speed' })[id ?? 0] ?? `Tag ${id}`,
    value: (_id: number | null | undefined, v: number) => `${v} rpm`,
};
vi.mock('./useTagInfo', () => ({ useTagInfo: () => info }));

// The sentences are those of internal/sequences/run.go, runs.go and interlock.go.
describe('useRunText', () => {
    beforeAll(async () => { await i18n.changeLanguage('en'); });
    const text = () => renderHook(() => useRunText()).result.current;
    const ev = (kind: string, detail: string) => ({ id: 1, kind, step: 0, detail, user_id: null, at: '2026-01-01T00:00:00Z' });

    it('names the tags of a condition', () => {
        expect(text().condition('t3 >= 1 && t11 == 0')).toBe('Flow ≥ 1 && Speed = 0');
    });
    it('says why a step failed', () => {
        expect(text().stepReason('step "Empty": "t3 < 1" not true within 1m30s')).toEqual({ step: 'Empty', why: 'the condition Flow < 1 did not come true within 1 min 30 s' });
        expect(text().stepReason('step "Set": write refused: tag 11: interlock_blocked: interlock "Pump": High pressure: tripped: an operator must reset the interlock')?.why)
            .toBe('Speed not written, stopped by the interlock "Pump", tripped by "High pressure" and to be reset');
    });
    it('reads the refusals of an interlock and leaves the unknown ones as they are', () => {
        expect(text().writeError('interlock_blocked: interlock "Pump": Valve open: permissive is false')).toContain('the permissive "Valve open" is missing');
        expect(text().writeError('interlock "Pump": Valve open: permissive cannot be evaluated (an input has bad quality)')).toContain('cannot be evaluated');
        expect(text().writeError('MQTT is not available')).toBe('MQTT is not available');
    });
    it('says who or what stopped the run', () => {
        expect(text().outcome('operator', 'ended')).toBe('Aborted by the operator.');
        expect(text().outcome('the engine changed (a restart or a failover)', 'held')).toContain('Check the plant');
        expect(text().outcome('something new', 'ended')).toBe('Ended: something new');
    });
    it('reads the log and does not repeat the step', () => {
        expect(text().logDetail(ev('step_started', 'Empty'), 'Empty')).toBe('');
        expect(text().logDetail(ev('writes', '2 written, 1 refused'), 'Empty')).toBe('2 written, 1 refused');
        expect(text().logDetail(ev('engine_changed', 'hold'), 'Empty')).toBe('Hold the run');
        expect(text().logDetail(ev('abort_writes', 't3=0 ok; t11=5 refused: timeout: driver did not respond'), 'Empty'))
            .toBe('Wrote 0 rpm to Flow; 5 rpm not written to Speed: the driver did not respond');
    });
});
