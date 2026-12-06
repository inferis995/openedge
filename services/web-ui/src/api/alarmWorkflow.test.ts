import { describe, expect, it } from 'vitest';
import { formatSeconds, isAlarmEvent, kpiTone, stateRank, ALARM_STATES } from './alarmWorkflow';
import it_ from '@/i18n/locales/it/alarm-workflow.json';
import en from '@/i18n/locales/en/alarm-workflow.json';

type Tree = { [k: string]: string | Tree };

function keys(t: Tree, prefix = ''): string[] {
    return Object.entries(t).flatMap(([k, v]) => (typeof v === 'string' ? [prefix + k] : keys(v, prefix + k + '.')));
}

describe('alarm workflow helpers', () => {
    it('formats durations', () => {
        expect(formatSeconds(null)).toBe('—');
        expect(formatSeconds(12)).toBe('12 s');
        expect(formatSeconds(120)).toBe('2 min');
        expect(formatSeconds(125)).toBe('2 min 05 s');
        expect(formatSeconds(3600)).toBe('1 h');
        expect(formatSeconds(5400)).toBe('1 h 30 min');
    });

    it('puts what needs the operator first', () => {
        const sorted = [...ALARM_STATES, 'NORM' as const].sort((a, b) => stateRank(a) - stateRank(b));
        expect(sorted.slice(0, 3)).toEqual(['UNACK', 'RTNUN', 'ACKED']);
        expect(sorted[sorted.length - 1]).toBe('NORM');
    });

    it('tells alarm transitions from tag values on the socket', () => {
        expect(isAlarmEvent({ kind: 'alarm', tag_id: 1, status: 'ACTIVE', ts: 1 })).toBe(true);
        expect(isAlarmEvent({ tag_id: 1, v: 3, ts: 1, q: 0 })).toBe(false);
        expect(isAlarmEvent(null)).toBe(false);
    });

    it('colours a KPI against the ISA-18.2 references', () => {
        expect(kpiTone(1, 1, 2)).toBe('good');
        expect(kpiTone(1.5, 1, 2)).toBe('warn');
        expect(kpiTone(3, 1, 2)).toBe('bad');
    });

    it('has every string in Italian and in English', () => {
        expect(keys(it_ as Tree).sort()).toEqual(keys(en as Tree).sort());
    });
});
