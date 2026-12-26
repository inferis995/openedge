import { describe, expect, it } from 'vitest';
import type { TFunction } from 'i18next';
import en from '@/i18n/locales/en/quality.json';
import it_ from '@/i18n/locales/it/quality.json';
import { QUALITY_REASONS, qualityHint, qualityLabel, qualityTone } from './quality';

const t = ((key: string) => key) as unknown as TFunction;

describe('the quality of a value in words', () => {
    it('has a word and a sentence for every reason, in both languages', () => {
        for (const file of [en, it_]) {
            expect(Object.keys(file.quality.reason).sort()).toEqual([...QUALITY_REASONS].sort());
            expect(Object.keys(file.quality.reason_hint).sort()).toEqual([...QUALITY_REASONS].sort());
        }
    });

    it('says the reason when it knows it and the quality otherwise', () => {
        expect(qualityLabel(t, 2, 'comm_failure')).toBe('quality.reason.comm_failure');
        expect(qualityLabel(t, 2, 'a_reason_of_a_newer_driver')).toBe('quality.bad');
        expect(qualityLabel(t, undefined)).toBe('quality.unknown');
        expect(qualityHint(t, 1)).toBe('quality.uncertain_hint');
    });

    it('is red only for what is broken', () => {
        expect(qualityTone(0)).toBe('good');
        expect(qualityTone(2, 'device_error')).toBe('critical');
        expect(qualityTone(1, 'out_of_range')).toBe('warning');
        expect(qualityTone(2, 'disabled')).toBe('neutral');
        expect(qualityTone(0, 'manual')).toBe('warning');
        expect(qualityTone(1, 'simulated')).toBe('info');
    });
});
