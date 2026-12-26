import { describe, expect, it } from 'vitest';
import { listText } from './historyCsv';

describe('a list as a file', () => {
    it('opens in columns, with its accents, in Italian and in English', () => {
        const rows = [['Qualità', 'Valore'], ['=1+1', '1,5']];
        expect(listText(rows, 'it')).toBe('\ufeff"Qualità";"Valore"\r\n"\'=1+1";"1,5"\r\n');
        expect(listText(rows, 'en')).toBe('\ufeff"Qualità","Valore"\r\n"\'=1+1","1,5"\r\n');
    });
});
