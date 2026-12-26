import type { TFunction } from 'i18next';

/** The reasons an import refuses a row, as the server writes them, and their key. */
const REASONS: [RegExp, string][] = [
    [/^name: required$/, 'name'],
    [/^tax_code: letters and digits$/, 'tax_code'],
    [/^vat_number: letters and digits$/, 'vat_number'],
    [/^country: /, 'country'],
    [/^cpv_codes: "(?<value>.*)" is not a CPV code/, 'cpv'],
    [/^relevance: "(?<value>.*)" is not one of the criteria$/, 'relevance'],
    [/^relevance_reason: say why/, 'relevance_reason'],
    [/^remote_note: say what/, 'remote_note'],
    [/^two suppliers of the register match this row/, 'two_matches'],
    [/^the same supplier as row (?<row>\d+)$/, 'same_row'],
    [/^"(?<value>.*)" is not an IP address: left out$/, 'ip'],
    [/^"(?<value>.*)" is not a MAC address: left out$/, 'mac'],
    [/^role "(?<value>.*)" is not one of the list: left out$/, 'role'],
    [/^no name, IP, MAC, hostname or serial number: skipped$/, 'nothing'],
];

/** Why a row was refused, in the user's language; a reason not known here stays as the server wrote it. */
export function importRowError(t: TFunction, reason: string): string {
    for (const [pattern, key] of REASONS) {
        const m = pattern.exec(reason);
        if (m) return t(`importRow.${key}`, { ...m.groups });
    }
    return reason;
}
