import { describe, expect, it } from 'vitest';
import type { TagAlarmRule } from '@/api/alarms';
import type { HistoryEvent } from '@/api/history';
import { limitLines, onChart, outagesOf } from './useTrendMarks';

const w = { start: 1000, end: 9000 };
const event = (timestamp: number, status: string, gateway_id = 1, message = ''): HistoryEvent => ({ timestamp, type: 'connection', source: `plc${gateway_id}`, gateway_id, status, message });
const spans = (e: HistoryEvent[], before?: HistoryEvent[]) => outagesOf(e, w, before).map(o => [o.gateway, o.status, o.from, o.to]);

describe('outages', () => {
    it('go from when a gateway went away to when it came back', () => {
        expect(spans([event(2000, 'offline'), event(3000, 'online'), event(5000, 'error'), event(6000, 'online')])).toEqual([[1, 'offline', 2000, 3000], [1, 'error', 5000, 6000]]);
    });
    it('begin with the window when it was already away, and go on when it did not come back', () => {
        expect(spans([event(2000, 'online'), event(8000, 'offline')])).toEqual([[1, 'offline', 1000, 2000], [1, 'offline', 8000, null]]);
    });
    it('go on from before the window, also when nothing happens in it', () => {
        expect(spans([], [event(200, 'offline', 1), event(300, 'online', 2)])).toEqual([[1, 'offline', 200, null]]);
        expect(spans([event(2000, 'online')], [event(200, 'error')])).toEqual([[1, 'error', 200, 2000]]);
    });
    it('are once each while the window moves and what was before it is not here yet', () => {
        expect(spans([event(1000, 'offline'), event(2000, 'online')], [event(1000, 'offline')])).toEqual([[1, 'offline', 1000, 2000]]);
    });
    it('are of each gateway by itself', () => {
        expect(spans([event(2000, 'offline', 1), event(2500, 'offline', 2), event(3000, 'online', 2), event(4000, 'online', 1)])).toEqual([[1, 'offline', 2000, 4000], [2, 'offline', 2500, 3000]]);
    });
    it('said twice are one', () => {
        expect(spans([event(2000, 'offline'), event(2100, 'error'), event(3000, 'online'), event(3100, 'online')])).toEqual([[1, 'offline', 2000, 3000]]);
    });
});

it('thresholds are lines where there is a number to cross, and the rule is on', () => {
    const rule = (alarm_type: string, threshold: number | null, severity = 'WARNING', enabled = true): TagAlarmRule =>
        ({ tag_id: 1, alarm_type, threshold, severity, enabled, deadband: 0, delay_seconds: 0, message: '' });
    const lines = limitLines([rule('HIGH_HIGH', 85, 'CRITICAL'), rule('low', 0), rule('HIGH', null), rule('LOW_LOW', 3, 'INFO', false), rule('RATE_OF_CHANGE', 5)], v => `${v} °C`);
    expect(lines).toEqual([{ value: 85, label: 'HH 85 °C', tone: 'critical' }, { value: 0, label: 'L 0 °C', tone: 'warning' }]);
});

it('the chart has only what it was asked to show, the list has all', () => {
    const marks = (['alarm', 'outage', 'note'] as const).map((kind, i) => ({ id: String(i), kind, from: i, to: null, tone: 'info' as const, title: '', text: '' }));
    expect(onChart(marks, ['notes', 'alarms']).map(m => m.kind)).toEqual(['alarm', 'note']);
});
