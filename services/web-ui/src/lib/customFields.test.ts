import { describe, expect, it } from 'vitest';
import type { CustomFieldDef } from '@/api/customFields';
import { bySection, canEdit, changedValues, checkValue, defaultsOf, formatValue, keyFromLabel, lockedIn, parseNumber } from './customFields';

const def = (p: Partial<CustomFieldDef>): CustomFieldDef => ({
    id: 1, entity: 'production_order', key: 'f', label: 'F', type: 'text', required: false, visible_roles: [], editable_roles: [],
    locked_states: [], position: 1, version: 1, created_at: '', updated_at: '', ...p,
});

describe('custom fields on the client', () => {
    it('formats each type the language\'s way', () => {
        expect(formatValue(def({ type: 'number', unit: 'kg', decimals: 2 }), 1234.5, 'it')).toBe('1.234,50 kg');
        expect(formatValue(def({ type: 'number', decimals: 1 }), 1234.5, 'en')).toBe('1,234.5');
        expect(formatValue(def({ type: 'boolean' }), true, 'it')).toBe('Sì');
        expect(formatValue(def({ type: 'date' }), '2026-03-01', 'it')).toBe('01/03/2026');
        const choice = def({ type: 'multi_choice', options: [{ value: 'a', label: 'Alfa', label_en: 'Alpha' }, { value: 'b', label: 'Beta' }] });
        expect(formatValue(choice, ['a', 'b'], 'en')).toBe('Alpha, Beta');
        expect(formatValue(def({ type: 'link', link_entity: 'lot' }), 7, 'it', { 7: 'L-7' })).toBe('L-7');
        expect(formatValue(def({}), null, 'it')).toBe('');
    });

    it('mirrors the server\'s rule of who changes a field', () => {
        expect(canEdit(def({}), 'admin')).toBe(true);
        expect(canEdit(def({}), 'user')).toBe(false); // an order's field is the administrators'
        expect(canEdit(def({ editable_roles: ['admin', 'user'] }), 'user')).toBe(true);
        expect(canEdit(def({ entity: 'lot' }), 'user')).toBe(true); // members write lots
        expect(canEdit(def({ entity: 'lot', visible_roles: ['admin'] }), 'user')).toBe(false);
        expect(lockedIn(def({ locked_states: ['completed'] }), 'completed')).toBe(true);
        expect(lockedIn(def({ locked_states: ['completed'] }), 'running')).toBe(false);
    });

    it('checks values before sending', () => {
        expect(checkValue(def({ required: true }), '')).toEqual({ code: 'required' });
        expect(checkValue(def({ type: 'number', min: 0 }), '-1')).toEqual({ code: 'min', param: '0' });
        expect(checkValue(def({ type: 'number' }), '1.234,5')).toBeNull();
        expect(checkValue(def({ type: 'integer' }), 1.5)).toEqual({ code: 'type' });
        expect(checkValue(def({ regex: '[A-Z]{2}-\\d{3}' }), 'AB-123')).toBeNull();
        expect(checkValue(def({ regex: '[A-Z]{2}-\\d{3}' }), 'AB-12')).toEqual({ code: 'regex' });
        expect(checkValue(def({ type: 'email' }), 'x@y')).toEqual({ code: 'type' });
        expect(checkValue(def({ type: 'url' }), 'https://example.com/a.pdf')).toBeNull();
        expect(checkValue(def({ type: 'multi_choice', max: 1 }), ['a', 'b'])).toEqual({ code: 'max', param: '1' });
    });

    it('sends only what the user may change and changed', () => {
        const defs = [def({ key: 'a', editable_roles: ['admin', 'user'] }), def({ key: 'b' }), def({ key: 'c', editable_roles: ['admin', 'user'] })];
        expect(changedValues(defs, 'user', { a: 'x', b: 'y', c: 'z' }, { a: 'x2', b: 'y2', c: '' })).toEqual({ a: 'x2', c: null });
        expect(changedValues(defs, 'admin', { a: 'x' }, { a: 'x' })).toEqual({});
    });

    it('reads numbers, keys, defaults and sections', () => {
        expect(parseNumber('1.234,5')).toBe(1234.5);
        expect(parseNumber('1,234.5')).toBe(1234.5);
        expect(parseNumber('12.5')).toBe(12.5);
        expect(parseNumber('abc')).toBeNull();
        expect(keyFromLabel('Data di scadenza')).toBe('data_di_scadenza');
        expect(keyFromLabel('Priorità')).toBe('priorita');
        expect(keyFromLabel('2° turno')).toBe('turno');
        expect(defaultsOf([def({ key: 'cavita', default: 4 }), def({ key: 'x' })])).toEqual({ cavita: 4 });
        const groups = bySection([def({ key: 'a', section: 'Cliente', position: 1 }), def({ key: 'b', position: 2 }), def({ key: 'c', section: 'Cliente', position: 3 })]);
        expect(groups.map(([s, l]) => [s, l.map((d) => d.key)])).toEqual([['', ['b']], ['Cliente', ['a', 'c']]]);
    });
});
