import { useState, type ComponentProps, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { SlidersHorizontal, X } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { IconButton } from '@/components/ui/icon-button';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { formatInstant, formatSpan, zoneOf } from '@/lib/trendFormat';
import { ANALYSIS_TABS, type TrendTab } from '@/lib/trendView';
import { cn } from '@/lib/utils';
import type { AnalysisView } from './AnalysisPanel';
import { PenStroke } from './chart/PenStroke';
import { readPen } from './chart/reading';
import { colorOf, type ChartSpec } from './chart/scene';
import type { Stage } from './chart/stage';
import type { Measure } from './chart/types';
import { useStage } from './chart/useStage';
import { PenCards } from './PenCards';
import { PenTable } from './PenTable';

const isAnalysis = (tab: TrendTab): tab is AnalysisView => (ANALYSIS_TABS as TrendTab[]).includes(tab);

/** What is under the chart: the pens, what the server says about them, the readings, what happened. */
export function BottomPanel({ tab, onTab, measure, onMeasure, onLook, table, analysis, readings, events, phone, tz }: {
    tab: TrendTab;
    onTab: (t: TrendTab) => void;
    measure: Measure;
    onMeasure: (m: Measure) => void;
    onLook: (w: { from: number; to: number }) => void;
    table: ComponentProps<typeof PenTable>;
    /** Made only when they are looked at: each asks the server. */
    analysis: (view: AnalysisView) => ReactNode;
    readings: () => ReactNode;
    events: () => ReactNode;
    phone: boolean;
    tz: string;
}) {
    const { t, i18n } = useTranslation();
    const [last, setLast] = useState<AnalysisView>(isAnalysis(tab) ? tab : 'stats');
    const [sheet, setSheet] = useState(false);
    if (isAnalysis(tab) && tab !== last) setLast(tab);
    const { a, b } = measure;
    const time = (x: number) => formatInstant(x, tz, i18n.language, a !== null && b !== null && Math.abs(b - a) < 60_000 ? 'ms' : 'second');
    const shown = isAnalysis(tab) ? 'analysis' : tab;
    return (
        <Tabs value={shown} onValueChange={v => onTab(v === 'analysis' ? last : v as TrendTab)} className="flex min-h-0 flex-1 flex-col">
            <TabsList className="shrink-0 px-2">
                <TabsTrigger value="pens">{t('trendPage.tab_pens')}</TabsTrigger>
                <TabsTrigger value="analysis">{t('trendPage.tab_analysis')}</TabsTrigger>
                <TabsTrigger value="readings">{t('trendPage.tab_readings')}</TabsTrigger>
                <TabsTrigger value="events">{t('trendPage.tab_events')}</TabsTrigger>
            </TabsList>
            {(a !== null || b !== null) && (
                <div className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-1 border-b px-3 py-1 text-sm">
                    {a !== null && <span><b>A</b> {time(a)}</span>}
                    {b !== null && <span><b>B</b> {time(b)}</span>}
                    {a !== null && b !== null && a !== b && (
                        <>
                            <span>{t('trendPage.between', { time: formatSpan(b - a, i18n.language) })}</span>
                            <Button size="sm" variant="ghost" onClick={() => onLook({ from: Math.min(a, b), to: Math.max(a, b) })}>{t('trendPage.zoom_between')}</Button>
                        </>
                    )}
                    <IconButton icon={X} size="sm" className="ml-auto max-sm:size-11 pointer-coarse:size-11" label={t('trendPage.measure_off')} onClick={() => onMeasure({ a: null, b: null })} />
                </div>
            )}
            <div role="tabpanel" aria-label={t(shown === 'pens' ? 'trendPage.tab_pens' : shown === 'analysis' ? 'trendPage.tab_analysis' : shown === 'readings' ? 'trendPage.tab_readings' : 'trendPage.tab_events')}
                className={cn('min-h-0 flex-1 overflow-auto', (shown === 'analysis' || shown === 'readings') && 'p-3')}>
                {shown === 'pens' && !phone && <PenTable {...table} />}
                {shown === 'pens' && phone && (
                    <>
                        <Legend stage={table.stage} spec={table.spec} onHighlight={table.onHighlight} />
                        <div className="p-3 pt-0"><Button variant="outline" className="w-full" onClick={() => setSheet(true)}><SlidersHorizontal size={16} />{t('trendPage.edit_pens')}</Button></div>
                        <Dialog open={sheet} onOpenChange={setSheet}>
                            <DialogContent>
                                <DialogHeader>
                                    <DialogTitle>{t('trendPage.tab_pens')}</DialogTitle>
                                    <DialogDescription className="sr-only">{t('trendPage.edit_pens')}</DialogDescription>
                                </DialogHeader>
                                <PenCards {...table} />
                            </DialogContent>
                        </Dialog>
                    </>
                )}
                {isAnalysis(tab) && analysis(tab)}
                {tab === 'readings' && readings()}
                {tab === 'events' && events()}
            </div>
        </Tabs>
    );
}

/** On a phone: the pens with their values, a line each, at the instant touched or the last one. */
function Legend({ stage, spec, onHighlight }: { stage: Stage; spec: ChartSpec; onHighlight: (id: number | null) => void }) {
    const { t } = useTranslation();
    useStage(stage);
    const at = stage.cursor?.at ?? Math.min(stage.window.to, stage.now);
    return (
        <>
            <p className="px-3 pt-2 text-xs text-muted-foreground">
                {t('trendPage.values_at', { time: formatInstant(at, spec.tz, spec.lang, 'second', stage.now), zone: zoneOf(at, spec.tz, spec.lang) })}
            </p>
            <ul className="divide-y px-3">
                {spec.pens.map(p => {
                    const r = readPen(stage, p, stage.cursor?.at ?? null, spec, t);
                    const on = spec.highlighted === p.id;
                    return (
                        <li key={p.id}>
                            <button type="button" aria-pressed={on} onClick={() => onHighlight(on ? null : p.id)}
                                className={cn('flex min-h-11 w-full items-center gap-2 py-1.5 text-left text-sm', on && 'font-semibold', p.hidden && 'opacity-50')}>
                                <PenStroke color={colorOf(spec.theme, p.slot)} slot={p.slot} />
                                <span className="min-w-0 flex-1">
                                    <span className="block truncate">{p.label}</span>
                                    {r.note && r.value !== null && <span className="block truncate text-xs font-normal text-muted-foreground">{r.note}</span>}
                                </span>
                                <span className="shrink-0 text-right font-semibold">
                                    {r.text}{r.unit && <span className="font-normal text-muted-foreground"> {r.unit}</span>}
                                    {r.other !== undefined && <span className="block text-xs font-normal text-muted-foreground">{r.other}</span>}
                                </span>
                            </button>
                        </li>
                    );
                })}
            </ul>
        </>
    );
}

/** Between the chart and what is under it: dragged, or moved with the arrows. */
export function Divider({ height, max, onHeight, onReset }: { height: number; max: number; onHeight: (h: number) => void; onReset: () => void }) {
    const { t } = useTranslation();
    const set = (h: number) => onHeight(Math.round(Math.min(max, Math.max(0, h))));
    const drag = (e: PointerEvent<HTMLDivElement>) => {
        if (!(e.buttons & 1)) return;
        const box = e.currentTarget.parentElement?.getBoundingClientRect();
        if (box) set(box.bottom - e.clientY);
    };
    const key = (e: KeyboardEvent) => {
        const by = e.key === 'ArrowUp' ? 24 : e.key === 'ArrowDown' ? -24 : 0;
        if (!by) return;
        e.preventDefault();
        set(height + by);
    };
    return (
        <div role="separator" aria-orientation="horizontal" tabIndex={0} aria-label={t('trendPage.divider')} aria-valuemin={0} aria-valuemax={max} aria-valuenow={height}
            onPointerDown={e => e.currentTarget.setPointerCapture(e.pointerId)} onPointerMove={drag} onKeyDown={key} onDoubleClick={onReset}
            className="group relative z-10 h-1.5 shrink-0 cursor-row-resize touch-none border-y bg-muted outline-hidden hover:bg-accent focus-visible:bg-primary" />
    );
}
