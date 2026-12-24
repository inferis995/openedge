import { useState, type DragEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { HistoryAnalysis, HistoryTag } from '@/api/history';
import { ArrowDown, ArrowUp, Eye, EyeOff, GripVertical, Trash2 } from '@/components/icons';
import { IconButton } from '@/components/ui/icon-button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { isState, valueAt } from '@/lib/trendData';
import { formatValue, NONE } from '@/lib/trendFormat';
import type { PenView, ScaleMode } from '@/lib/trendView';
import { scaleKey } from '@/lib/trendLanes';
import { PenSettings } from './PenSettings';
import { PenStroke } from './chart/PenStroke';
import { penText, readPen } from './chart/reading';
import { colorOf, type ChartPen, type ChartSpec, type Scene, type SceneScale } from './chart/scene';
import type { Stage } from './chart/stage';
import type { Measure } from './chart/types';
import { useStage } from './chart/useStage';

export interface PenTableProps {
    stage: Stage;
    spec: ChartSpec;
    tags: ReadonlyMap<number, HistoryTag>;
    paths: (id: number) => string;
    stats: ReadonlyMap<number, HistoryAnalysis> | undefined;
    statsError: boolean;
    /** Of the other period. */
    otherStats?: ReadonlyMap<number, HistoryAnalysis>;
    measure: Measure;
    /** Between A and B, from the server. */
    between: ReadonlyMap<number, HistoryAnalysis> | undefined;
    scales: () => Scene | null;
    onPen: (id: number, c: Partial<Omit<PenView, 'id'>>) => void;
    onScale: (key: string, m: ScaleMode | null) => void;
    onRemove: (id: number) => void;
    onMove: (id: number, to: number) => void;
    onHighlight: (id: number | null) => void;
}

/** The pens with their figures: the chart's legend, and the chart for who cannot see it. */
export function PenTable(p: PenTableProps) {
    const { t } = useTranslation();
    const [over, setOver] = useState<number | null>(null);
    const measuring = p.measure.a !== null || p.measure.b !== null, both = p.measure.a !== null && p.measure.b !== null;
    const drop = (e: DragEvent, i: number) => {
        const id = Number(e.dataTransfer.getData('application/x-openedge-pen'));
        setOver(null);
        if (!id) return;
        e.preventDefault();
        e.stopPropagation();
        p.onMove(id, i);
    };
    return (
        <Table aria-label={t('trendPage.pens')}>
            <TableHeader>
                <TableRow>
                    <TableHead className="w-24"><span className="sr-only">{t('trendPage.col_line')}</span></TableHead>
                    <TableHead>{t('trendPage.col_pen')}</TableHead>
                    <TableHead className="text-right">{t('trendPage.col_value')}</TableHead>
                    <TableHead className="text-right">{t('trendPage.col_min')}</TableHead>
                    <TableHead className="text-right">{t('trendPage.col_average')}</TableHead>
                    <TableHead className="text-right">{t('trendPage.col_max')}</TableHead>
                    {measuring && <TableHead className="text-right">A</TableHead>}
                    {measuring && <TableHead className="text-right">B</TableHead>}
                    {both && <TableHead className="text-right">{t('trendPage.col_delta')}</TableHead>}
                    {both && <TableHead className="text-right">{t('trendPage.col_slope')}</TableHead>}
                    {both && <TableHead className="text-right"><abbr title={t('trendPage.col_between_long')} className="no-underline">{t('trendPage.col_between')}</abbr></TableHead>}
                    <TableHead className="hidden text-right xl:table-cell">{t('trendPage.col_scale')}</TableHead>
                    <TableHead className="w-28"><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {p.spec.pens.map((pen, i) => (
                    <TableRow key={pen.id} aria-selected={p.spec.highlighted === pen.id}
                        className={cn('cursor-pointer', p.spec.highlighted === pen.id && 'bg-accent hover:bg-accent', over === i && 'border-t-2 border-t-primary')}
                        onClick={e => { if (!(e.target as HTMLElement).closest('button, a, input, select, label')) p.onHighlight(p.spec.highlighted === pen.id ? null : pen.id); }}
                        onDragOver={e => { if (e.dataTransfer.types.includes('application/x-openedge-pen')) { e.preventDefault(); setOver(i); } }}
                        onDragLeave={() => setOver(null)} onDrop={e => drop(e, i)}>
                        <PenRow {...p} pen={pen} index={i} measuring={measuring} both={both} />
                    </TableRow>
                ))}
            </TableBody>
        </Table>
    );
}

const figure = 'whitespace-nowrap py-1 text-right';
/** The ends of a scale are on parts of its step: they may need a figure more than its numbers. */
const scaleDecimals = (r: SceneScale) => (Number(r.min.toFixed(r.ticks.decimals)) === r.min && Number(r.max.toFixed(r.ticks.decimals)) === r.max ? r.ticks.decimals : r.ticks.decimals + 1);

function PenRow({ pen, index, measuring, both, ...p }: PenTableProps & { pen: ChartPen; index: number; measuring: boolean; both: boolean }) {
    const { t } = useTranslation();
    const { spec, stats, otherStats } = p;
    const state = isState(pen.tag);
    const s = stats?.get(pen.id), o = otherStats?.get(pen.id), mid = p.between?.get(pen.id);
    const number = (v: number | null | undefined) => (state ? NONE : v === undefined && !stats ? (p.statsError ? NONE : '…') : formatValue(v, pen.tag.decimals, spec.lang));
    const tag = p.tags.get(pen.id);
    const key = scaleKey({ id: pen.id, unit: pen.tag.unit, own: pen.own }, spec.layout);
    const range = p.scales()?.lanes.flatMap(l => l.ranges).find(r => r.pens.includes(pen.id));
    const own: [number, number] | null = pen.tag.range_min !== undefined && pen.tag.range_max !== undefined ? [pen.tag.range_min, pen.tag.range_max] : null;
    const Pair = ({ a, b }: { a: string; b?: string }) => (
        <>{a}{b !== undefined && <span className="block text-xs text-muted-foreground" title={t('trendPage.other_period')}>{b}</span>}</>
    );
    return (
        <>
            <TableCell className="py-1">
                <span className="flex items-center gap-1">
                    <span draggable role="button" tabIndex={0} aria-label={t('trendPage.order_pen', { name: pen.label })} title={t('trendPage.drag_to_order')}
                        className="hidden cursor-grab rounded-sm py-2 text-muted-foreground outline-hidden focus-visible:ring-2 focus-visible:ring-ring lg:block"
                        onKeyDown={e => {
                            const by = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0;
                            if (by) { e.preventDefault(); p.onMove(pen.id, index + by); }
                        }}
                        onDragStart={e => { e.dataTransfer.setData('application/x-openedge-pen', String(pen.id)); e.dataTransfer.effectAllowed = 'move'; }}>
                        <GripVertical size={16} />
                    </span>
                    <IconButton icon={pen.hidden ? EyeOff : Eye} size="sm" className="max-sm:size-11" aria-pressed={!pen.hidden}
                        label={t(pen.hidden ? 'trendPage.show_pen' : 'trendPage.hide_pen', { name: pen.label })} onClick={() => p.onPen(pen.id, { hidden: !pen.hidden })} />
                    <PenStroke color={colorOf(spec.theme, pen.slot)} slot={pen.slot} width={pen.width + 1} className={cn(pen.hidden && 'opacity-30')} />
                </span>
            </TableCell>
            <TableCell className="py-1 sm:w-full sm:max-w-0">
                <span className="flex min-w-0 items-baseline gap-3 max-sm:flex-col max-sm:items-end max-sm:gap-0">
                    <button type="button" aria-pressed={spec.highlighted === pen.id} title={t('trendPage.highlight', { name: pen.label })}
                        onClick={() => p.onHighlight(spec.highlighted === pen.id ? null : pen.id)}
                        className={cn('max-w-full shrink-0 truncate text-left font-medium max-sm:min-h-11', pen.hidden && 'text-muted-foreground')}>{pen.label}</button>
                    <span className="min-w-0 truncate text-xs text-muted-foreground" title={p.paths(pen.id)}>{p.paths(pen.id)}</span>
                </span>
            </TableCell>
            <TableCell className={cn(figure, 'min-w-28 whitespace-nowrap font-semibold')}><LiveValue pen={pen} stage={p.stage} spec={spec} /></TableCell>
            <TableCell className={figure}><Pair a={number(s?.min)} b={o && number(o.min)} /></TableCell>
            <TableCell className={figure}><Pair a={number(s?.average)} b={o && number(o.average)} /></TableCell>
            <TableCell className={figure}><Pair a={number(s?.max)} b={o && number(o.max)} /></TableCell>
            {measuring && <MeasureCells pen={pen} both={both} mid={state ? undefined : mid} {...p} />}
            <TableCell className="hidden whitespace-nowrap py-1 text-right text-muted-foreground xl:table-cell">
                {range?.ticks.at.length ? `${formatValue(range.min, scaleDecimals(range), spec.lang)} – ${formatValue(range.max, scaleDecimals(range), spec.lang)}` : NONE}
            </TableCell>
            <TableCell className="py-1">
                <span className="flex justify-end">
                    <IconButton icon={ArrowUp} size="sm" className="max-sm:size-11 lg:hidden" disabled={index === 0} label={t('trendPage.move_up', { name: pen.label })} onClick={() => p.onMove(pen.id, index - 1)} />
                    <IconButton icon={ArrowDown} size="sm" className="max-sm:size-11 lg:hidden" disabled={index === spec.pens.length - 1} label={t('trendPage.move_down', { name: pen.label })} onClick={() => p.onMove(pen.id, index + 1)} />
                    <PenSettings pen={pen} pens={spec.pens} series={spec.theme.series} tagLine={pen.line ? undefined : tag?.line} scale={spec.scales[key]} range={own}
                        shown={range ? [range.min, range.max] : null} sharesScale={(range?.pens.length ?? 0) > 1}
                        onChange={c => p.onPen(pen.id, c)} onScale={m => p.onScale(key, m)} />
                    <IconButton icon={Trash2} size="sm" className="max-sm:size-11" label={t('trendPage.remove_pen', { name: pen.label })} onClick={() => p.onRemove(pen.id)} />
                </span>
            </TableCell>
        </>
    );
}

/** Where the cursor is, or the last one. */
function LiveValue({ pen, stage, spec }: { pen: ChartPen; stage: Stage; spec: ChartSpec }) {
    const { t } = useTranslation();
    useStage(stage);
    const r = readPen(stage, pen, stage.cursor?.at ?? null, spec, t);
    return (
        <span title={r.note}>
            <span className={cn(r.note === t('trendPage.read_uncertain') && 'underline decoration-dotted underline-offset-4')}>{r.text}</span>
            {r.unit && <span className="font-normal text-muted-foreground"> {r.unit}</span>}
            {r.other !== undefined && <span className="block text-xs font-normal text-muted-foreground" title={t('trendPage.other_period')}>{r.other}</span>}
        </span>
    );
}

const HOUR = 3600e3;

function MeasureCells({ pen, both, mid, stage, spec, measure }: PenTableProps & { pen: ChartPen; both: boolean; mid: HistoryAnalysis | undefined }) {
    useStage(stage, false, 1000);
    const trace = stage.traces.get(pen.id);
    const { a, b } = measure;
    const at = (x: number | null) => (x === null ? null : valueAt(trace, x));
    const va = at(a), vb = at(b);
    const text = (v: typeof va) => (v ? penText(pen, v, trace?.texts ?? [], spec) : NONE);
    const state = isState(pen.tag);
    const delta = va && vb && va.value !== null && vb.value !== null && !state ? vb.value - va.value : null;
    const hours = a !== null && b !== null ? (b - a) / HOUR : 0;
    const d = pen.tag.decimals;
    return (
        <>
            <TableCell className={figure}>{text(va)}</TableCell>
            <TableCell className={figure}>{text(vb)}</TableCell>
            {both && <TableCell className={cn(figure, 'font-semibold')}>{delta === null ? NONE : `${delta > 0 ? '+' : ''}${formatValue(delta, d, spec.lang)}`}</TableCell>}
            {both && (
                <TableCell className={figure}>
                    {delta === null || !hours ? NONE : <>{formatValue(delta / hours, d, spec.lang)}<span className="text-muted-foreground"> {pen.tag.unit}/h</span></>}
                </TableCell>
            )}
            {both && <TableCell className={figure}>{formatValue(mid?.average, d, spec.lang)}</TableCell>}
        </>
    );
}
