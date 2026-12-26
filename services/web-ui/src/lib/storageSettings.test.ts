import { describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import {
    buildChange, changesOf, decimalsIn, estimateSpace, everyOneStored, formatBytes, mostPerDay, NEW_TAG_STORAGE, splitTime, storageErrors, storageState,
    storageWords, timeWords, withMode, type StorageValue,
} from './storageSettings';

const t = i18n.getFixedT('it'), en = i18n.getFixedT('en');
const temp = { data_type: 'REAL', unit: '°C' }, pump = { data_type: 'BOOL', unit: '' };
const v = (o: Partial<StorageValue>): StorageValue => ({ ...NEW_TAG_STORAGE, ...o });
const words = (o: Partial<StorageValue>, tag = temp, max = 600) => storageWords(v(o), tag, max, 'it', t);

describe('the settings in words', () => {
    it('say when a value is stored', () => {
        expect(words({ deadband: 0.5, min_interval_ms: 1000 })).toBe('Salva quando cambia di almeno 0,5\u00a0°C, non più di una volta al secondo, e comunque ogni 10 minuti.');
        expect(words({})).toBe('Salva quando cambia, e comunque ogni 10 minuti.');
        expect(words({ min_interval_ms: 5000, max_interval_s: 3600 })).toBe('Salva quando cambia, non più di una volta ogni 5 secondi, e comunque ogni ora.');
        expect(words({ max_interval_s: 0 })).toBe('Salva quando cambia. Finché resta fermo non scrive niente.');
        expect(words({ mode: 'all' })).toBe('Salva ogni lettura che arriva.');
        expect(words({ mode: 'interval', min_interval_ms: 60_000 })).toBe('Salva una lettura ogni minuto, che il valore cambi o no.');
        expect(words({ historize: false })).toBe('Non viene salvato: del tag si vede solo il valore attuale.');
        expect(storageWords(v({ deadband: 0.5 }), temp, 600, 'en', en)).toBe('Stores when it changes by at least 0.5\u00a0°C, and in any case every 10 minutes.');
    });
    it('do not speak of an amount where there is none', () => {
        expect(words({ deadband: 0.5 }, pump)).toBe('Salva quando cambia, e comunque ogni 10 minuti.');
    });
    it('follow the longest interval of the installation', () => {
        expect(words({}, temp, 0)).toBe('Salva quando cambia. Finché resta fermo non scrive niente.');
        expect(words({ max_interval_s: 60 }, temp, 0)).toBe('Salva quando cambia, e comunque ogni minuto.');
    });
});

describe('lengths of time', () => {
    it('are said in the unit they were meant in', () => {
        expect(splitTime(90_000, ['s', 'min', 'h'])).toEqual({ n: 90, unit: 's' });
        expect(splitTime(120_000, ['s', 'min', 'h'])).toEqual({ n: 2, unit: 'min' });
        expect(splitTime(0, ['s', 'min'])).toEqual({ n: 0, unit: 's' });
        expect(timeWords(250, 'it', t)).toBe('250 millisecondi');
        expect(timeWords(86_400_000, 'it', t)).toBe('1 giorno');
        expect(timeWords(5_460_000, 'it', t)).toBe('91 minuti');
        expect(decimalsIn(0.25)).toBe(2);
        expect(decimalsIn(3)).toBe(0);
        expect(decimalsIn(1e-7)).toBe(7);
    });
});

describe('settings the server would refuse', () => {
    it('are said before', () => {
        expect(storageErrors(v({}))).toEqual({});
        expect(storageErrors(v({ deadband: -1 }))).toEqual({ deadband: 'deadband' });
        expect(storageErrors(v({ deadband: NaN }))).toEqual({ deadband: 'deadband' });
        expect(storageErrors(v({ mode: 'interval' }))).toEqual({ min_interval_ms: 'interval_missing' });
        expect(storageErrors(v({ min_interval_ms: 86_400_001 }))).toEqual({ min_interval_ms: 'min_too_long' });
        expect(storageErrors(v({ max_interval_s: 40_000_000 }))).toEqual({ max_interval_s: 'max_range' });
        expect(storageErrors(v({ min_interval_ms: 60_000, max_interval_s: 10 }))).toEqual({ max_interval_s: 'max_below_min' });
        expect(storageErrors({ historize: true })).toEqual({});
    });
    it('are not left behind by a change of mode', () => {
        expect(withMode(v({}), 'interval').min_interval_ms).toBe(60_000);
        expect(withMode(v({ mode: 'interval', min_interval_ms: 60_000 }), 'change').min_interval_ms).toBe(0);
        expect(withMode(v({ min_interval_ms: 1000 }), 'all').min_interval_ms).toBe(0);
    });
});

describe('a change', () => {
    it('has only what differs, a deadband of zero included', () => {
        expect(changesOf({ ...v({ deadband: 0.1 }), ...temp }, { deadband: 0, mode: 'change' })).toEqual({ deadband: 0 });
        expect(changesOf({ ...v({}), ...pump }, { deadband: 0.5, trend_line: 'linear', max_interval_s: 60 })).toEqual({ max_interval_s: 60 });
        expect(buildChange([1, 2], { deadband: 0, max_interval_s: null })).toEqual({ tag_ids: [1, 2], deadband: 0, max_interval_s: null });
    });
});

describe('what a tag makes', () => {
    const now = Date.UTC(2026, 11, 24), old = now - 3 * 86400e3;
    const s = (o: Partial<Parameters<typeof storageState>[0]>, max = 600) =>
        storageState({ historize: true, readings_24h: 3, last_at: now - 1000, mode: 'change', max_interval_s: null, ...o }, now, max);
    it('is worth a look when it is nothing, or far too much', () => {
        expect(s({})).toBe('ok');
        expect(s({ readings_24h: 0, last_at: null })).toBe('never');
        expect(s({ readings_24h: 0, last_at: old })).toBe('silent');
        expect(s({ readings_24h: 500_000 })).toBe('many');
        expect(s({ readings_24h: 500_000, historize: false })).toBe('off');
    });
    it('is not silent when it has nothing to say', () => {
        // Stored on change only, a valve that did not move wrote nothing.
        expect(s({ readings_24h: 0, last_at: old, max_interval_s: 0 })).toBe('ok');
        expect(s({ readings_24h: 0, last_at: old }, 0)).toBe('ok');
        expect(s({ readings_24h: 0, last_at: old, max_interval_s: 0, mode: 'interval' })).toBe('silent');
        // Written, but not in the hourly summaries yet.
        expect(s({ readings_24h: 0 })).toBe('ok');
    });
    it('is all stored when it arrives every eight hours', () => {
        const lab = { historize: true, readings_24h: 3 }, plc = { historize: true, readings_24h: 5000 };
        expect(everyOneStored(lab, v({ deadband: 0.5 }), 600)).toBe(true);
        expect(everyOneStored(lab, v({ mode: 'all' }), 600)).toBe(true);
        expect(everyOneStored(plc, v({}), 600)).toBe(false);
        // Only when it changes: one like the last is left out.
        expect(everyOneStored(lab, v({ max_interval_s: 0 }), 600)).toBe(false);
        expect(everyOneStored(lab, v({ mode: 'interval', min_interval_ms: 86_400_000 }), 600)).toBe(false);
        expect(everyOneStored({ historize: true, readings_24h: 0 }, v({}), 600)).toBe(false);
    });
    it('takes about a hundred bytes a reading', () => {
        expect(estimateSpace(1_000_000, 90)).toEqual({ day: 1e8, kept: 9e9, days: 90, forever: false });
        expect(estimateSpace(1000, 0)).toEqual({ day: 1e5, kept: 365e5, days: 365, forever: true });
        expect(formatBytes(1e8, 'it')).toBe('100\u00a0MB');
        expect(formatBytes(9.04e9, 'it')).toBe('9\u00a0GB');
        expect(formatBytes(1.25e6, 'it')).toBe('1,3\u00a0MB');
        expect(formatBytes(0, 'it')).toBe('0\u00a0byte');
        expect(mostPerDay(v({ min_interval_ms: 1000 }))).toBe(86_400);
        expect(mostPerDay(v({}))).toBeNull();
    });
});
