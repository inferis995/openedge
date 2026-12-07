// Small pieces the HACCP pages share (kept apart from the components so
// fast refresh keeps working).

/** Critical limits as an inspector reads them: "≤ 4 °C", "0 … 4 °C". */
export function limitsText(c: { limit_min?: number | null; limit_max?: number | null; unit?: string }): string {
    const u = c.unit ? ` ${c.unit}` : '';
    if (c.limit_min != null && c.limit_max != null) return `${c.limit_min} … ${c.limit_max}${u}`;
    if (c.limit_min != null) return `≥ ${c.limit_min}${u}`;
    if (c.limit_max != null) return `≤ ${c.limit_max}${u}`;
    return '';
}

/** The usual critical limits of each kind of point (what Italian HACCP manuals use). */
export const CCP_PRESETS: Record<string, { unit: string; min?: number; max?: number }> = {
    cold_room: { unit: '°C', max: 4 },
    freezer: { unit: '°C', max: -18 },
    blast_chiller: { unit: '°C', max: 3 },
    cooking: { unit: '°C', min: 75 },
    hot_holding: { unit: '°C', min: 65 },
};

/** Units a control point is usually measured in. */
export const CCP_UNITS = ['°C', '°F', 'pH', '%', 'aw', 'ppm', 'min', 's', 'bar'];

/** The acceptable range as a sentence: "tra 0 e 4 °C", "≤ 4 °C". */
export function limitsSentence(c: { limit_min?: number | null; limit_max?: number | null; unit?: string }, and: string): string {
    const u = c.unit ? ` ${c.unit}` : '';
    if (c.limit_min != null && c.limit_max != null) return `${c.limit_min} ${and} ${c.limit_max}${u}`;
    return limitsText(c);
}

/** A typed number (comma or dot), null when the field is empty or not a number. */
export function numOrNull(s: string): number | null {
    const t = s.trim().replace(',', '.');
    if (t === '' || t === '-') return null;
    const v = Number(t);
    return Number.isFinite(v) ? v : null;
}

/** Whether a reading is within the critical limits (a value on a limit is). */
export function withinLimits(c: { limit_min?: number | null; limit_max?: number | null }, v: number): boolean {
    if (c.limit_min != null && v < c.limit_min) return false;
    if (c.limit_max != null && v > c.limit_max) return false;
    return true;
}

/** A number typed by an operator, with a comma or a dot; null when it is none. */
export function parseReading(s: string): number | null {
    const t = s.trim().replace(',', '.');
    if (t === '' || !/^[-+]?\d*\.?\d+$/.test(t)) return null;
    const v = Number(t);
    return Number.isFinite(v) ? v : null;
}
