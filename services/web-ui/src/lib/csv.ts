/**
 * A cell of a CSV that a person opens in a spreadsheet: quoted, and kept from
 * running as a formula (names and messages come from users and devices).
 */
export function csvCell(value: unknown): string {
    const s = value === null || value === undefined ? '' : String(value);
    const formula = /^[=+\-@\t\r\n]/.test(s) && !/^[+-]?[\d.,]+(e[+-]?\d+)?$/i.test(s);
    return `"${(formula ? `'${s}` : s).replace(/"/g, '""')}"`;
}

/** Rows as CSV text. */
export function toCsv(rows: readonly (readonly unknown[])[]): string {
    return rows.map(r => r.map(csvCell).join(',')).join('\n');
}
