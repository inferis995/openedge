/** A number as it is typed in a language, without thousands; empty when there is none. */
export function numberText(v: number | undefined | null, lang: string): string {
    if (v === undefined || v === null) return '';
    return lang.startsWith('it') ? String(v).replace('.', ',') : String(v);
}

/**
 * A number as typed, with a comma or a point for its decimals; null when
 * nothing is typed, undefined when it is no number. "1.200" is a thousand and
 * two hundred to an Italian and one and a fifth to an English reader.
 */
export function typedNumber(text: string, lang: string): number | null | undefined {
    const s = text.trim();
    if (s === '') return null;
    const thousands = lang.startsWith('it') ? /^-?[1-9]\d{0,2}(\.\d{3})+(,\d+)?$/ : /^-?[1-9]\d{0,2}(,\d{3})+(\.\d+)?$/;
    const plain = thousands.test(s) ? s.replace(lang.startsWith('it') ? /\./g : /,/g, '') : s;
    const n = Number(plain.replace(',', '.'));
    return Number.isFinite(n) ? n : undefined;
}
