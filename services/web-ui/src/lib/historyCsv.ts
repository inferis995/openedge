import { csvCell } from '@/lib/csv';
import { saveBlob } from '@/lib/download';
import { isoDay } from '@/lib/historyFormat';

/**
 * A list as a file for a spreadsheet: Italian Excel splits columns at the
 * semicolon, and without the mark at its start Excel misreads accents.
 */
export function listText(rows: readonly (readonly unknown[])[], lang: string): string {
    const comma = lang.startsWith('it') ? ';' : ',';
    return `\ufeff${rows.map((r) => `${r.map(csvCell).join(comma)}\r\n`).join('')}`;
}

/** Saves it under a name with today's date, of the plant. */
export const saveList = (name: string, rows: readonly (readonly unknown[])[], lang: string, tz: string) =>
    saveBlob(new Blob([listText(rows, lang)], { type: 'text/csv;charset=utf-8' }), `${name}-${isoDay(Date.now(), tz)}.csv`);
