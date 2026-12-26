const isNumber = (s: string) => /^[+-]?[\d.,]+(e[+-]?\d+)?$/i.test(s);

/**
 * A cell of a CSV that a person opens in a spreadsheet: quoted, and kept from
 * running as a formula (names and messages come from users and devices), also
 * where a spreadsheet with another separator than ours would cut it. The same
 * rule as internal/csvsafe.
 */
export function csvCell(value: unknown): string {
    const s = value === null || value === undefined ? '' : String(value);
    let safe = s;
    if (!isNumber(s)) {
        safe = s.split(/([;,\t\r\n])/).map((part, i) => {
            const first = i > 0 ? part.replace(/^"+/, '') : part;
            return /^[=+\-@]/.test(first) && !isNumber(part) ? `'${part}` : part;
        }).join('');
        if (/^[\t\r\n]/.test(s)) safe = `'${safe}`;
    }
    return `"${safe.replace(/"/g, '""')}"`;
}

/** Rows as CSV text. */
export function toCsv(rows: readonly (readonly unknown[])[]): string {
    return rows.map(r => r.map(csvCell).join(',')).join('\n');
}
