import { useEffect, useId, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';
import { formatInstant, formatSpan } from '@/lib/trendFormat';
import { Engine } from './engine';
import { listen } from './gestures';
import { onKey, type KeyHost } from './keys';
import { CursorLine, MeasureLines, Tooltip } from './Overlay';
import { MarksStrip } from './MarksStrip';
import { FONT, type Shade } from './paint';
import { readPen } from './reading';
import { AXIS_HEIGHT, type ChartSpec, type Scene } from './scene';
import type { Stage, Window } from './stage';
import type { Mark, Measure } from './types';

export interface TrendChartProps {
    stage: Stage;
    spec: ChartSpec;
    /** What the chart shows, for who does not see it. */
    label: string;
    marks?: Mark[];
    /** Rows are kept for them also while there are none: the chart does not jump. */
    markRows?: Mark['kind'][];
    onMark?: (m: Mark) => void;
    measure?: Measure;
    onMeasure?: (m: Measure) => void;
    hand?: boolean;
    /** The last instant there can be something at, when it is not now. */
    until?: number;
    onLook?: (w: Window) => void;
    onBack?: () => void;
    onStep?: (by: -1 | 1) => void;
    onZoom?: (factor: number, around?: number) => void;
    onNote?: (at: number) => void;
    /** After every drawing: the scales as they are. */
    onScene?: (s: Scene | null) => void;
    /** Over the chart: loading, nothing there, what went wrong. */
    children?: ReactNode;
    className?: string;
}

const useScene = (engine: Engine | null): Scene | null =>
    useSyncExternalStore(f => engine?.onDrawn(f) ?? (() => {}), () => engine?.scene ?? null);

const NOTHING: Measure = { a: null, b: null };

/** Curves, states, time and what happened, in one place. It fills the box it is in. */
export function TrendChart({
    stage, spec, label, marks, markRows, onMark, measure = NOTHING, onMeasure, hand = false, until, onLook, onBack, onStep, onZoom, onNote, onScene, children, className,
}: TrendChartProps) {
    const { t } = useTranslation();
    const hints = useId();
    const plot = useRef<HTMLDivElement>(null);
    const canvas = useRef<HTMLDivElement>(null);
    const [engine, setEngine] = useState<Engine | null>(null);
    const [selection, setSelection] = useState<{ x0: number; x1: number } | null>(null);
    const [pointed, setPointed] = useState<Mark | null>(null);
    const [spoken, setSpoken] = useState('');
    const scene = useScene(engine);
    useEffect(() => { onScene?.(scene); }, [scene, onScene]);

    useEffect(() => {
        if (!canvas.current) return;
        const e = new Engine(canvas.current, stage);
        setEngine(e);
        // Until the font is there the canvas writes with another one, and measures it.
        void document.fonts?.load(FONT).then(() => e.now(), () => {});
        return () => { e.destroy(); setEngine(null); };
    }, [stage]);

    const shades = useMemo<Shade[]>(() => {
        const over = (marks ?? []).filter(m => m.kind === 'note' && m.to !== null);
        return (pointed && !over.includes(pointed) ? [...over, pointed] : over).map(m => ({ from: m.from, to: m.to ?? stage.now }));
    }, [marks, pointed, stage]);
    useEffect(() => { engine?.set(spec, shades); }, [engine, spec, shades]);

    // The canvas is as high as what is seen of it; the lanes that do not fit scroll under the time axis.
    useEffect(() => {
        const el = plot.current;
        if (!el || !engine) return;
        const fit = () => engine.resize(el.clientWidth, el.clientHeight, el.scrollTop);
        const watch = new ResizeObserver(fit);
        watch.observe(el);
        el.addEventListener('scroll', fit, { passive: true });
        fit();
        return () => { watch.disconnect(); el.removeEventListener('scroll', fit); };
    }, [engine]);

    const live = useRef({ hand, until, onLook, onBack, onStep, onZoom, onNote, onMeasure, measure, spec });
    useEffect(() => { live.current = { hand, until, onLook, onBack, onStep, onZoom, onNote, onMeasure, measure, spec }; });
    const host = useMemo<KeyHost | null>(() => (engine ? {
        stage, scene: () => engine.scene, hand: () => live.current.hand,
        until: () => Math.max(stage.now, live.current.until ?? 0),
        look: w => live.current.onLook?.(w), back: () => live.current.onBack?.(), step: by => live.current.onStep?.(by), zoom: (f, at) => live.current.onZoom?.(f, at),
        select: setSelection, note: at => live.current.onNote?.(at),
        measure: (which, at) => live.current.onMeasure?.({ ...live.current.measure, [which]: at }),
        pens: () => (live.current.spec.highlighted !== null ? [live.current.spec.highlighted] : live.current.spec.pens.filter(p => !p.hidden).map(p => p.id)),
    } : null), [engine, stage]);
    const free = !!onLook;
    useEffect(() => (host && plot.current && free ? listen(plot.current, host) : undefined), [host, free]);

    const speak = () => {
        const at = stage.cursor?.at;
        if (at === undefined) { setSpoken(''); return; }
        const shown = spec.pens.filter(p => !p.hidden).slice(0, 6);
        setSpoken([formatInstant(at, spec.tz, spec.lang), ...shown.map(p => {
            const r = readPen(stage, p, at, spec, t);
            return `${p.label} ${r.text}${r.unit && ` ${r.unit}`}${r.note ? `, ${r.note}` : ''}`;
        })].join('. '));
    };

    const tall = scene ? scene.total + AXIS_HEIGHT : 0;
    return (
        <div className={cn('flex min-h-0 flex-col', className)}>
            {!!markRows?.length && (
                <MarksStrip scene={scene} marks={marks ?? []} rows={markRows} now={stage.now} spec={spec} onPoint={setPointed} onMark={onMark} />
            )}
            <div className="relative min-h-0 flex-1">
                <div ref={plot} tabIndex={0} role="application" aria-roledescription={t('trendPage.chart')} aria-label={label} aria-describedby={hints}
                    className={cn('absolute inset-0 touch-pan-y select-none overflow-x-hidden overflow-y-auto overscroll-contain outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                        hand ? 'cursor-grab active:cursor-grabbing' : 'cursor-crosshair')}
                    onKeyDown={e => {
                        if (e.target !== e.currentTarget || !host || !onKey(e, host)) return;
                        e.preventDefault();
                        speak();
                    }}
                    onBlur={() => { if (stage.cursor?.key) stage.point(null); }}>
                    <div style={{ height: tall }} className="min-h-full">
                        {/* uPlot sets the size of what is in it. */}
                        <div ref={canvas} className="sticky top-0 h-0 overflow-visible" aria-hidden="true" />
                    </div>
                </div>
                {scene && (
                    <div className="pointer-events-none absolute inset-0 overflow-hidden">
                        <CursorLine stage={stage} scene={scene} spec={spec} />
                        {selection && (
                            <div className="absolute top-0 border-x border-primary bg-primary/15"
                                style={{ left: selection.x0, width: selection.x1 - selection.x0, height: scene.axisTop }}>
                                <span className="absolute left-1/2 top-1 -translate-x-1/2 whitespace-nowrap rounded-sm bg-popover px-1.5 text-xs text-popover-foreground">
                                    {formatSpan(((selection.x1 - selection.x0) / scene.plotWidth) * (scene.window.to - scene.window.from), spec.lang)}
                                </span>
                            </div>
                        )}
                        {onMeasure && <MeasureLines scene={scene} spec={spec} measure={measure} onMeasure={onMeasure} plot={plot} />}
                    </div>
                )}
                {scene && <Tooltip stage={stage} scene={scene} spec={spec} />}
                {children}
            </div>
            <p id={hints} className="sr-only">{t('trendPage.keys_hint')}</p>
            <p className="sr-only" aria-live="polite">{spoken}</p>
        </div>
    );
}
