import { useLayoutEffect, useRef, type KeyboardEvent, type PointerEvent, type RefObject } from 'react';
import { useTranslation } from 'react-i18next';
import { usePhone } from '@/hooks/usePhone';
import { isState } from '@/lib/trendData';
import { fineness, formatInstant } from '@/lib/trendFormat';
import { cn } from '@/lib/utils';
import { readPen } from './reading';
import { colorOf, laneAt, rangeOf, timeOf, xOf, yOf, type ChartPen, type ChartSpec, type Scene } from './scene';
import type { Stage } from './stage';
import type { Measure } from './types';
import { useStage } from './useStage';
import { PenStroke } from './PenStroke';

/** The line under the pointer, with a dot on every curve. */
export function CursorLine({ stage, scene, spec }: { stage: Stage; scene: Scene; spec: ChartSpec }) {
    const { cursor } = useStage(stage);
    if (!cursor || cursor.at < scene.window.from || cursor.at > scene.window.to) return null;
    const x = xOf(scene, cursor.at);
    return (
        <>
            <div className="absolute top-0 w-px bg-foreground/60" style={{ left: x, height: scene.axisTop }} />
            {spec.pens.map(p => {
                if (p.hidden || isState(p.tag)) return null;
                const lane = scene.lanes.find(l => l.pens.includes(p.id)), range = lane && rangeOf(lane, p.id);
                const v = stage.valueAt(p.id, cursor.at);
                if (!lane || !range || v.value === null) return null;
                const y = yOf(lane, range, v.value), top = lane.y + lane.plotTop;
                if (y < top - 2 || y > top + lane.plotHeight + 2 || y > scene.axisTop || y < 0) return null;
                return (
                    <div key={p.id} className="absolute size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-card"
                        style={{ left: x, top: y, background: colorOf(spec.theme, p.slot) }} />
                );
            })}
        </>
    );
}

/** More pens than this do not fit beside the pointer: only those of the lane under it. */
const TOOLTIP_ROWS = 12;

export function Tooltip({ stage, scene, spec }: { stage: Stage; scene: Scene; spec: ChartSpec }) {
    const { t } = useTranslation();
    const brief = usePhone();
    const { cursor } = useStage(stage);
    const box = useRef<HTMLDivElement>(null);
    // Beside the pointer and inside the chart: that takes its size, which is of what it says.
    useLayoutEffect(() => {
        const el = box.current;
        if (!el || !cursor) return;
        const x = xOf(scene, cursor.at);
        const left = x + 16 + el.offsetWidth <= scene.width ? x + 16 : Math.max(4, x - 16 - el.offsetWidth);
        const top = Math.min(Math.max(4, cursor.y + 16), Math.max(4, scene.height - el.offsetHeight - 4));
        el.style.transform = `translate(${Math.round(left)}px, ${Math.round(top)}px)`;
    });
    if (!cursor || cursor.at < scene.window.from || cursor.at > scene.window.to) return null;

    const shown = spec.pens.filter(p => !p.hidden);
    const lane = laneAt(scene, cursor.y);
    const near = shown.length > TOOLTIP_ROWS && lane ? shown.filter(p => lane.pens.includes(p.id)) : shown;
    const rows = near.slice(0, TOOLTIP_ROWS), rest = shown.length - rows.length;
    const span = scene.window.to - scene.window.from;
    const fine = fineness(span, span / Math.max(1, ...shown.map(p => stage.traces.get(p.id)?.r.t.length ?? 0)) * 10);
    return (
        <div ref={box} aria-hidden="true"
            className="pointer-events-none absolute left-0 top-0 z-20 max-w-[min(26rem,calc(100%-0.5rem))] rounded-lg border bg-popover px-3 py-2 text-xs text-popover-foreground shadow-md">
            <p className="font-semibold">{formatInstant(cursor.at, spec.tz, spec.lang, fine, stage.now)}</p>
            {stage.under && (
                <p className="text-muted-foreground">{t('trendPage.compared_with', { time: formatInstant(stage.under(cursor.at), spec.tz, spec.lang, fine, stage.now) })}</p>
            )}
            <div className="mt-1 grid grid-cols-[auto_minmax(0,1fr)_auto] items-baseline gap-x-2 gap-y-0.5">
                {rows.map(p => <Row key={p.id} pen={p} stage={stage} spec={spec} at={cursor.at} marked={p.id === spec.highlighted} brief={brief} />)}
            </div>
            {rest > 0 && <p className="mt-1 text-muted-foreground">{t('trendPage.more_pens', { count: rest })}</p>}
        </div>
    );
}

/** brief: how the value came is written under the chart, where there is room for it. */
function Row({ pen, stage, spec, at, marked, brief }: { pen: ChartPen; stage: Stage; spec: ChartSpec; at: number; marked: boolean; brief: boolean }) {
    const { t } = useTranslation();
    const r = readPen(stage, pen, at, spec, t, 'second');
    const note = brief || (r.value === null && !r.unit) ? undefined : r.note; // without a value it is in its place
    return (
        <>
            <PenStroke color={colorOf(spec.theme, pen.slot)} slot={pen.slot} className="self-center" />
            <span className={cn('truncate', marked ? 'font-semibold' : 'text-muted-foreground')}>{pen.label}</span>
            <span className="max-w-48 truncate text-right font-semibold">
                {r.value === null && !r.unit ? <span className="font-normal text-muted-foreground">{r.note ?? r.text}</span>
                    : <>{r.text}{r.unit && <span className="font-normal text-muted-foreground"> {r.unit}</span>}</>}
            </span>
            {(note || r.other !== undefined) && (
                <span className="col-span-2 col-start-2 -mt-0.5 text-right text-muted-foreground">
                    {note}{note && r.other !== undefined && ', '}{r.other !== undefined && t('trendPage.other_value', { value: r.other })}
                </span>
            )}
        </>
    );
}

/** The two measuring cursors: dragged by hand, or moved with the arrows once focused. */
export function MeasureLines({ scene, spec, measure, onMeasure, plot }: {
    scene: Scene; spec: ChartSpec; measure: Measure; onMeasure: (m: Measure) => void; plot: RefObject<HTMLDivElement | null>;
}) {
    const { t } = useTranslation();
    const { from, to } = scene.window;
    const perPx = (to - from) / scene.plotWidth;
    const set = (which: 'a' | 'b', at: number) => onMeasure({ ...measure, [which]: Math.round(Math.min(to, Math.max(from, at))) });
    const drag = (which: 'a' | 'b') => (e: PointerEvent<HTMLDivElement>) => {
        if (!(e.buttons & 1) || !plot.current) return;
        e.stopPropagation();
        set(which, timeOf(scene, e.clientX - plot.current.getBoundingClientRect().left));
    };
    const key = (which: 'a' | 'b', at: number) => (e: KeyboardEvent) => {
        const by = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0;
        if (by) set(which, at + by * perPx * (e.shiftKey ? 20 : 1));
        else if (e.key === 'Home') set(which, from);
        else if (e.key === 'End') set(which, to);
        else if (e.key === 'Delete' || e.key === 'Backspace') onMeasure({ ...measure, [which]: null });
        else return;
        e.preventDefault();
        e.stopPropagation();
    };
    const { a, b } = measure;
    return (
        <>
            {a !== null && b !== null && Math.max(a, b) > from && Math.min(a, b) < to && (
                <div className="absolute top-0 bg-foreground/5" style={{
                    left: Math.max(scene.left, xOf(scene, Math.min(a, b))),
                    width: Math.min(scene.left + scene.plotWidth, xOf(scene, Math.max(a, b))) - Math.max(scene.left, xOf(scene, Math.min(a, b))),
                    height: scene.axisTop,
                }} />
            )}
            {(['a', 'b'] as const).map(which => {
                const at = measure[which];
                if (at === null || at < from || at > to) return null;
                const name = which.toUpperCase();
                return (
                    <div key={which} role="slider" tabIndex={0} aria-label={t('trendPage.measure_cursor', { name })}
                        aria-valuemin={from} aria-valuemax={to} aria-valuenow={at} aria-valuetext={formatInstant(at, spec.tz, spec.lang, 'ms')}
                        className="group pointer-events-auto absolute top-0 flex w-6 -translate-x-1/2 cursor-ew-resize touch-none justify-center outline-hidden max-sm:w-11"
                        style={{ left: xOf(scene, at), height: scene.axisTop }}
                        onPointerDown={e => { e.stopPropagation(); e.currentTarget.setPointerCapture(e.pointerId); }}
                        onPointerMove={drag(which)} onKeyDown={key(which, at)} onDoubleClick={e => e.stopPropagation()}>
                        <span className="h-full w-0.5 bg-foreground" />
                        <span className="absolute bottom-0 flex size-5 items-center justify-center rounded-t-md bg-foreground text-xs font-semibold text-background group-focus-visible:ring-2 group-focus-visible:ring-ring group-focus-visible:ring-offset-2">
                            {name}
                        </span>
                    </div>
                );
            })}
        </>
    );
}
