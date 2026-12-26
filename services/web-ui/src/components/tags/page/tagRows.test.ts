import { afterEach, describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import type { Tag } from '@/types';
import { formatTagValue } from './tagRows';

const tag = (over: Partial<Tag>) => ({ id: 1, gateway_id: 1, code: 'DB1.0', data_type: 'REAL', historize: true, ...over }) as Tag;
const show = (over: Partial<Tag>, value: unknown) => formatTagValue(tag(over), { value, timestamp: 0, quality: 192 });

afterEach(() => i18n.changeLanguage('it'));

describe('the value of a tag in the list', () => {
    it('says a state as On and Off, also when it comes as a number', () => {
        expect(show({ data_type: 'BOOL' }, true)).toBe('On');
        expect(show({ data_type: 'BOOL', eu_decimals: 2 }, 1)).toBe('On');
        expect(show({ data_type: 'BOOL', eu_decimals: 2 }, 0)).toBe('Off');
    });

    it('keeps the decimals of an integer that is scaled', async () => {
        await i18n.changeLanguage('it');
        expect(show({ data_type: 'INT' }, 1234)).toBe((1234).toLocaleString('it'));
        expect(show({ data_type: 'INT', scaling_enabled: true, eu_decimals: 1 }, 57.34)).toBe('57,3');
    });

    it('has the numbers of the language, and a dash for no value', async () => {
        await i18n.changeLanguage('it');
        expect(show({ eu_decimals: 2 }, 2.2)).toBe('2,20');
        expect(show({}, null)).toBe('–');
        await i18n.changeLanguage('en');
        expect(show({ eu_decimals: 2 }, 2.2)).toBe('2.20');
    });
});
