import { beforeEach, describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import { importRowError } from './importRowError';

beforeEach(() => i18n.changeLanguage('it'));

describe('importRowError', () => {
    it.each([
        ['name: required', 'Manca il nome'],
        ['"10.0.0" is not an IP address: left out', '“10.0.0” non è un indirizzo IP, il dato è stato saltato'],
        ['the same supplier as row 4', 'Stesso fornitore della riga 4'],
        ['something new', 'something new'],
    ])('%s', (reason, text) => expect(importRowError(i18n.t, reason)).toBe(text));
});
