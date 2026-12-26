import { beforeEach, expect, it } from 'vitest';
import i18n from '@/i18n';
import type { TagFields } from '@/types';
import { changedFields, fitted, NEW_TAG, refusalText, tagProblems } from './tagFields';

const tag: TagFields = { ...NEW_TAG, alias: 'P', code: 'DB1.DBD0' };
/** What is sent differently from what is in the form. */
const putBack = (patch: Partial<TagFields>, driver?: string) => changedFields({ ...tag, ...patch }, fitted({ ...tag, ...patch }, driver));

beforeEach(async () => { await i18n.changeLanguage('it'); });

it('puts back only what is wrong and no longer on the form', () => {
    expect(putBack({ historize_deadband: -1, historize_mode: 'all', historize_min_interval_ms: 500 })).toEqual({ historize_deadband: 0 });
    expect(putBack({ historize_mode: 'interval' })).toEqual({ historize_mode: 'change' });
    expect(putBack({ data_type: 'BOOL', eu_decimals: 20 })).toEqual({ eu_decimals: 2 });
    expect(putBack({ data_type: 'STRING', value_labels: { on: 'Acceso' } })).toEqual({ value_labels: {} });
    expect(putBack({ scaling_enabled: true, scaling_mode: 'table', scaling_table: [[0, 0], [1, 1]], scaling_raw_min: NaN })).toEqual({ scaling_raw_min: 0 });
    expect(putBack({ scaling_table: [[NaN, 1]] })).toEqual({ scaling_table: [] });
    expect(putBack({ write_access: 'none', write_min: 9, write_max: 1 })).toEqual({ write_min: null, write_max: null });
    expect(putBack({ write_access: 'none', write_min: 1, write_max: 9, scaling_table: null as never })).toEqual({});
    // The driver decides too: who listens has no rhythm, and an input cannot be written.
    expect(putBack({ scan_rate_ms: 10 }, 'MQTT')).toEqual({ scan_rate_ms: null });
    expect(putBack({ code: '30001', write_min: 9, write_max: 1 }, 'MODBUS_TCP')).toEqual({ write_min: null, write_max: null });
    expect(putBack({ code: '40001', scan_rate_ms: 10, write_min: 9, write_max: 1 }, 'MODBUS_TCP')).toEqual({});
    // On the form it is said, not changed.
    expect(putBack({ historize: true, historize_deadband: -1 })).toEqual({});
    expect(tagProblems(fitted({ ...tag, historize: true, historize_deadband: -1 }))).toEqual({ historize_deadband: { code: 'negative' } });
});

it('says a refusal in the words of the form, and in the server\'s when there are none', () => {
    const said = (r: Parameters<typeof refusalText>[1]) => refusalText(i18n.t, r);
    expect(said({ code: 'too_long', field: 'eu_unit', max: 32, value: 'the unit is…' })).toBe('Unità: troppo lungo, al massimo 32 caratteri');
    expect(said({ code: 'taken', field: 'alias' })).toBe('Nome: un altro tag di questo gateway ha già questo nome');
    expect(said({ code: 'something_new', field: 'filter_s', value: 'no' })).toBe('Filtro: il server non lo accetta: no');
});
