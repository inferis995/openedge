// Small pieces the HACCP pages share (kept apart from the components so
// fast refresh keeps working).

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

/** What is wrong with the critical limits, as an i18n key; NaN is a text that is not a number. */
export function limitsProblem({ limit_min: min, limit_max: max }: { limit_min?: number | null; limit_max?: number | null }): string | null {
    if (Number.isNaN(min) || Number.isNaN(max)) return 'tags.problem.bad_number';
    if (min == null && max == null) return 'vx.ccp.need_limit';
    return min != null && max != null && min > max ? 'vx.ccp.range_invalid' : null;
}

/** Whether a reading is within the critical limits (a value on a limit is). */
export function withinLimits(c: { limit_min?: number | null; limit_max?: number | null }, v: number): boolean {
    if (c.limit_min != null && v < c.limit_min) return false;
    if (c.limit_max != null && v > c.limit_max) return false;
    return true;
}
