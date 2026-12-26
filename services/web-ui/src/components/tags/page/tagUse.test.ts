import { expect, it } from 'vitest';
import i18n from '@/i18n';
import { linkOf, namesText, usesText } from './tagUse';

it('names in words the action to be signed, and opens schedules and scenes', async () => {
    await i18n.changeLanguage('it');
    expect(usesText(i18n.t, [{ kind: 'signature', name: 'tag.write' }, { kind: 'schedule', id: 3, name: 'Notte' }])).toBe('Orari: Notte; Firme elettroniche: Tag, scrittura');
    expect(linkOf({ kind: 'schedule', id: 3, name: 'Notte' })).toBe('/automation/schedules/3');
    expect(linkOf({ kind: 'scene', id: 5, name: 'Lavaggio' })).toBe('/automation/scenes');
});

it('names the first few, and counts the others', async () => {
    await i18n.changeLanguage('it');
    expect(namesText(i18n.t, ['A', 'B', 'C'])).toBe('A, B, C');
    expect(namesText(i18n.t, ['A', 'B', 'C', 'D', 'E'])).toBe('A, B, C e altri 2');
});
