import type { TFunction } from 'i18next';
import { forecastAt } from '@/lib/forecastTrend';
import { isState, valueAt, type ValueAt } from '@/lib/trendData';
import { formatInstant, formatInterval, formatValue, formatWindow, NONE, stateName, type Fine } from '@/lib/trendFormat';
import type { ChartPen, ChartSpec } from './scene';
import type { Stage } from './stage';

/** What a pen is worth at an instant, in words: the tooltip, the pen table and the screen reader say the same. */
export interface PenReading {
    text: string;
    unit: string;
    value: number | null;
    /** Average of an interval, doubtful, read long before… */
    note?: string;
    /** In the other period. */
    other?: string;
}

/** Live, and not heard of for this long: the figure says of when it is. */
const STALE = 15_000;

type Spec = Pick<ChartSpec, 'words' | 'lang' | 'tz'>;

export function penText(pen: ChartPen, v: ValueAt, texts: string[], spec: Spec): string {
    if (v.value === null) return NONE;
    return isState(pen.tag) ? stateName(pen.tag, v.value, texts, spec.words, spec.lang) : formatValue(v.value, pen.tag.decimals, spec.lang);
}

export function readPen(stage: Stage, pen: ChartPen, at: number | null, spec: Spec, t: TFunction, fine: Fine = 'second'): PenReading {
    const trace = stage.traces.get(pen.id);
    const v = stage.valueAt(pen.id, at);
    const state = isState(pen.tag);
    const number = (x: number | null | undefined) => formatValue(x, pen.tag.decimals, spec.lang);
    const out: PenReading = { text: penText(pen, v, trace?.texts ?? [], spec), unit: v.value === null || state ? '' : pen.tag.unit, value: v.value };
    if (v.value === null) {
        const f = at === null ? null : forecastAt(stage.forecasts.get(pen.id), at);
        if (f && v.why === 'after') {
            return { ...out, text: number(f.value), unit: pen.tag.unit, note: t('trendPage.read_forecast', { lo: number(f.lo), hi: number(f.hi) }) };
        }
        if (trace) out.note = t(v.why === 'bad' ? 'trendPage.read_bad' : v.why === 'after' ? 'trendPage.read_after' : 'trendPage.read_none');
    } else if (v.until !== undefined && at !== null) {
        const every = formatInterval(trace?.intervals?.every ?? '', spec.lang);
        if (!state) out.note = t('trendPage.read_average', { every, lo: number(v.min), hi: number(v.max) });
        else if (v.min !== v.max) out.note = t('trendPage.read_changed', { every });
    } else if (v.quality === 1) {
        out.note = t('trendPage.read_uncertain');
    } else if (at === null && stage.live && stage.now - stage.latest(pen.id) > STALE) {
        out.note = t('trendPage.read_known', { time: formatInstant(stage.latest(pen.id), spec.tz, spec.lang, fine) });
    } else if (at !== null) {
        // The value is right, and it is good to know that nobody read it just then.
        const far = (stage.window.to - stage.window.from) / 50;
        if (v.next === undefined && at - v.at > far) out.note = t('trendPage.read_at', { time: formatInstant(v.at, spec.tz, spec.lang, fine) });
        else if (v.next !== undefined && Math.min(at - v.at, v.next - at) > far / 5 && v.next - v.at > far) out.note = t('trendPage.read_between', { period: formatWindow(v.at, v.next, spec.tz, spec.lang) });
    }
    const over = stage.others.get(pen.id);
    if (over) out.other = penText(pen, valueAt(over, at ?? Math.min(stage.window.to, stage.now)), over.texts, spec);
    return out;
}
