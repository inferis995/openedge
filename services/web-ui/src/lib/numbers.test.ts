import { expect, it } from 'vitest';
import i18n from '@/i18n';
import { numberOrNull, numberText, readNumber } from './numbers';

const read = async (lang: string, ...texts: string[]) => {
    await i18n.changeLanguage(lang);
    return texts.map(readNumber);
};

it('reads a comma or a dot before the decimals, in both languages', async () => {
    for (const lang of ['it', 'en']) {
        expect(await read(lang, '12,5', '12.5', ' -18 ', '+3', ',5', '5,', '1e-3', '10000')).toEqual([12.5, 12.5, -18, 3, 0.5, 5, 0.001, 10000]);
        expect(await read(lang, '', '  ', '-', 'abc', '1,2,3', '0x10', '1.234,5', '1 000', '1e999')).toEqual([null, null, NaN, NaN, NaN, NaN, NaN, NaN, NaN]);
    }
});

it('refuses the thousands separator of the language, and only that one', async () => {
    expect(await read('it', '10.000', '-1.234.567', '10,000', '1,234', '0.125', '10.0000')).toEqual([NaN, NaN, 10, 1.234, 0.125, 10]);
    expect(await read('en', '10,000', '-1,234,567', '10.000', '1.234', '0,125', '10,0000')).toEqual([NaN, NaN, 10, 1.234, 0.125, 10]);
    expect(numberOrNull('10,000')).toBeNull();
});

it('writes a number so that it can be read back', async () => {
    for (const lang of ['it', 'en']) {
        await i18n.changeLanguage(lang);
        for (const n of [0, -1.234, 10000, 1234.5, 0.001, 1e21]) expect(readNumber(numberText(n))).toBe(n);
    }
    await i18n.changeLanguage('it');
    expect(numberText(1.234)).toBe('1,234');
});
