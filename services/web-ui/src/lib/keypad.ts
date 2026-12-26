// The keypad of the operator panel: what a key makes of what was typed.

/** At most this many digits: more is a key held down. */
const MAX = 9;

export function typeKey(typed: string, key: string): string {
    if (key === '⌫') return typed.slice(0, -1);
    if (key === ',') return typed.includes(',') ? typed : `${typed || '0'},`;
    if (typed.replace(',', '').length >= MAX) return typed;
    return typed === '0' ? key : typed + key;
}

export function typedQuantity(typed: string): number {
    const n = Number(typed.replace(',', '.'));
    return Number.isFinite(n) ? n : 0;
}
