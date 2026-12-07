// The guided "costruttore" of calculated tags and rules: the common cases,
// picked from a list and filled in with tags and numbers, written out as the
// expression the editor takes. Nothing here evaluates anything: the preview
// is the API's own test endpoint, on the text this produces.

export type CalcRecipe = 'sum' | 'average' | 'difference' | 'energy' | 'counter';
export const CALC_RECIPES: CalcRecipe[] = ['sum', 'average', 'difference', 'energy', 'counter'];

export interface CalcRecipeParams {
    /** The tags, as the expression names them (tagReference). */
    refs: string[];
    /** The window of energy and counter: "15m", "1h". */
    window: string;
    /** A counter's largest value, for its rollover; empty when unknown. */
    counterMax?: string;
}

/** How many tags a recipe takes: [minimum, maximum]. */
export function recipeArity(r: CalcRecipe): [number, number] {
    switch (r) {
        case 'sum': case 'average': return [2, 8];
        case 'difference': return [2, 2];
        default: return [1, 1];
    }
}

/** A duration as the expression language takes it: "15m", "1h", "30s". */
export const isWindow = (w: string) => /^\d+(s|m|h|d)$/.test(w.trim());

export interface CalcRecipeResult {
    expression: string;
    /** The evaluation the expression needs: windows want a period equal to the window. */
    trigger: 'on_change' | 'periodic';
    period?: string;
    /** A unit to suggest when the user has not set one. */
    unit?: string;
}

/** The expression of a recipe, or null while its inputs are incomplete. */
export function buildCalcExpression(recipe: CalcRecipe, p: CalcRecipeParams): CalcRecipeResult | null {
    const refs = p.refs.filter(Boolean);
    const [min] = recipeArity(recipe);
    if (refs.length < min) return null;
    switch (recipe) {
        case 'sum':
            return { expression: refs.join(' + '), trigger: 'on_change' };
        case 'average':
            return { expression: `(${refs.join(' + ')}) / ${refs.length}`, trigger: 'on_change' };
        case 'difference':
            return { expression: `${refs[0]} - ${refs[1]}`, trigger: 'on_change' };
        case 'energy':
            if (!isWindow(p.window)) return null;
            // integral() is in value·hours: kW over the window gives kWh.
            return { expression: `integral(${refs[0]}, "${p.window.trim()}")`, trigger: 'periodic', period: p.window.trim(), unit: 'kWh' };
        case 'counter': {
            if (!isWindow(p.window)) return null;
            const max = (p.counterMax ?? '').trim();
            if (max && !/^\d+$/.test(max)) return null;
            return {
                expression: `counter_delta(${refs[0]}, "${p.window.trim()}"${max ? `, ${max}` : ''})`,
                trigger: 'periodic', period: p.window.trim(),
            };
        }
    }
}

export type Comparator = '>' | '>=' | '<' | '<=';
export const COMPARATORS: Comparator[] = ['>', '>=', '<', '<='];

export interface ThresholdRuleParams {
    ref: string;
    op: Comparator;
    threshold: string;
    /** How long the condition must hold: "5m"; empty or "0" for at once. */
    duration: string;
    /** A dead band: the rule clears only once the value is back past it. Empty for none. */
    hysteresis?: string;
}

export interface ThresholdRuleResult {
    condition: string;
    clearCondition: string;
    forText: string;
}

const num = (s: string) => (s.trim() !== '' && Number.isFinite(Number(s.trim().replace(',', '.'))) ? Number(s.trim().replace(',', '.')) : null);
const fmt = (n: number) => String(Math.round(n * 1e6) / 1e6);

/**
 * "This tag above that value for this long": the rule's condition, the
 * delay, and — with a dead band — the condition that clears it, so a value
 * hovering on the threshold does not open and close the alarm every second.
 */
export function buildThresholdRule(p: ThresholdRuleParams): ThresholdRuleResult | null {
    const th = num(p.threshold);
    if (!p.ref || th === null) return null;
    const duration = p.duration.trim() || '0';
    if (duration !== '0' && !isWindow(duration)) return null;
    const h = p.hysteresis ? num(p.hysteresis) : null;
    if (p.hysteresis && p.hysteresis.trim() !== '' && (h === null || h < 0)) return null;
    let clearCondition = '';
    if (h !== null && h > 0) {
        const above = p.op === '>' || p.op === '>=';
        clearCondition = above ? `${p.ref} < ${fmt(th - h)}` : `${p.ref} > ${fmt(th + h)}`;
    }
    return { condition: `${p.ref} ${p.op} ${fmt(th)}`, clearCondition, forText: duration };
}
