import { describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import { fmtLimits, fmtReading, fmtSpan } from './haccpText';

describe('HACCP figures as people read them', () => {
    it('writes readings and limits in the language of who reads', async () => {
        await i18n.changeLanguage('it');
        expect(fmtReading(4.934518304391601, 'it')).toBe('4,93');
        expect(fmtLimits({ limit_max: -18 }, 'it', i18n.t)).toBe('≤ -18');
        expect(fmtLimits({ limit_min: 71.5 }, 'it', i18n.t)).toBe('≥ 71,5');
        expect(fmtLimits({ limit_min: 5.1, limit_max: 5.4 }, 'it', i18n.t)).toBe('da 5,1 a 5,4');
        expect(fmtLimits({}, 'it', i18n.t)).toBe('');
    });

    it('never rounds a reading across its limit', () => {
        expect(fmtReading(71.4987, 'it', { limit_min: 71.5 })).toBe('71,499');
        expect(fmtReading(4.0004, 'it', { limit_max: 4 })).toBe('4,0004');
        expect(fmtReading(3.9999, 'it', { limit_max: 4 })).toBe('4');
    });

    it('writes a length of time without losing the minutes', () => {
        expect(fmtSpan(25, 'it')).toMatch(/^25\smin$/);
        expect(fmtSpan(180, 'it')).toMatch(/^3\sh$/);
        expect(fmtSpan(145, 'it')).toMatch(/^2\sh 25\smin$/);
        expect(fmtSpan(4320, 'it')).toMatch(/^3\sgiorni$/);
    });
});
