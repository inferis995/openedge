import { useState, type DragEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { HistoryAnalysis, HistoryTag } from '@/api/history';
import { ArrowDown, ArrowUp, Eye, EyeOff, GripVertical, Trash2 } from '@/components/icons';
import { IconButton } from '@/components/ui/icon-button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { NONE } from '@/lib/trendFormat';
import type { PenView, ScaleMode } from '@/lib/trendView';
import { LiveScale, LiveValue } from './LiveValue';
import { drawnScale, measured, penFigures } from './penFigures';
import { PenSettings } from './PenSettings';
import { PenStroke } from './chart/PenStroke';
import { colorOf, type ChartPen, type ChartSpec, type Scene } from './chart/scene';
import type { Stage } from './chart/stage';
import type { Measure } from './chart/types';
import { useStage } from './chart/useStage';

const PEN_DRAG = 'application/x-openedge-pen';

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
    betweenError: boolean;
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
        const id = Number(e.dataTransfer.getData(PEN_DRAG));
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
                    {both && <TableHead className="whitespace-nowrap text-right">{t('trendPage.col_delta')}</TableHead>}
                    {both && <TableHead className="whitespace-nowrap text-right">{t('trendPage.col_slope')}</TableHead>}
                    {both && <TableHead className="whitespace-nowrap text-right"><abbr title={t('trendPage.col_between_long')} className="no-underline">{t('trendPage.col_between')}</abbr></TableHead>}
                    <TableHead className="hidden text-right xl:table-cell">{t('trendPage.col_scale')}</TableHead>
                    <TableHead className="w-28"><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {p.spec.pens.map((pen, i) => (
                    <TableRow key={pen.id} aria-selected={p.spec.highlighted === pen.id}
                        className={cn('cursor-pointer', p.spec.highlighted === pen.id && 'bg-accent hover:bg-accent', over === i && 'border-t-2 border-t-primary')}
                        onClick={e => { if (!(e.target as HTMLElement).closest('button, a, input, select, label')) p.onHighlight(p.spec.highlighted === pen.id ? null : pen.id); }}
                        onDragOver={e => { if (e.dataTransfer.types.includes(PEN_DRAG)) { e.preventDefault(); setOver(i); } }}
                        onDragLeave={() => setOver(null)} onDrop={e => drop(e, i)}>
                        <PenRow {...p} pen={pen} index={i} measuring={measuring} both={both} />
                    </TableRow>
                ))}
            </TableBody>
        </Table>
    );
}

const figure = 'whitespace-nowrap py-1 text-right';
/** With the figure in it: one that is missing is quieter. */
const figureOf = (text: string, className?: string) => cn(figure, className, text === NONE && 'font-normal text-muted-foreground');

function PenRow({ pen, index, measuring, both, ...p }: PenTableProps & { pen: ChartPen; index: number; measuring: boolean; both: boolean }) {
    const { t } = useTranslation();
    const { spec } = p, f = penFigures(p, pen);
    return (
        <>
            <TableCell className="py-1">
                <span className="flex items-center gap-1">
                    <span draggable role="button" tabIndex={0} aria-label={t('trendPage.order_pen', { name: pen.label })} title={t('trendPage.drag_to_order')}
                        className="cursor-grab rounded-sm py-2 text-muted-foreground pointer-coarse:hidden outline-hidden focus-visible:ring-2 focus-visible:ring-ring"
                        onKeyDown={e => {
                            const by = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0;
                            if (by) { e.preventDefault(); p.onMove(pen.id, index + by); }
                        }}
                        onDragStart={e => { e.dataTransfer.setData(PEN_DRAG, String(pen.id)); e.dataTransfer.effectAllowed = 'move'; }}>
                        <GripVertical size={16} />
                    </span>
                    <IconButton icon={pen.hidden ? EyeOff : Eye} size="sm" className="pointer-coarse:size-11" aria-pressed={!pen.hidden}
                        label={t(pen.hidden ? 'trendPage.show_pen' : 'trendPage.hide_pen', { name: pen.label })} onClick={() => p.onPen(pen.id, { hidden: !pen.hidden })} />
                    <PenStroke color={colorOf(spec.theme, pen.slot)} slot={pen.slot} width={pen.width + 1} className={cn(pen.hidden && 'opacity-30')} />
                </span>
            </TableCell>
            <TableCell className="w-full min-w-32 max-w-0 py-1">
                <span className="flex min-w-0 items-baseline gap-3">
                    <button type="button" aria-pressed={spec.highlighted === pen.id} title={t('trendPage.highlight', { name: pen.label })}
                        onClick={() => p.onHighlight(spec.highlighted === pen.id ? null : pen.id)}
                        className={cn('max-w-full shrink-0 truncate text-left font-medium', pen.hidden && 'text-muted-foreground')}>{pen.label}</button>
                    <span className="min-w-0 truncate text-xs text-muted-foreground" title={p.paths(pen.id)}>{p.paths(pen.id)}</span>
                </span>
            </TableCell>
            <TableCell className={cn(figure, 'min-w-28 font-semibold')}><LiveValue pen={pen} stage={p.stage} spec={spec} /></TableCell>
            <TableCell className={figureOf(f.window.min)}><Pair a={f.window.min} b={f.other?.min} /></TableCell>
            <TableCell className={figureOf(f.window.average)}><Pair a={f.window.average} b={f.other?.average} /></TableCell>
            <TableCell className={figureOf(f.window.max)}><Pair a={f.window.max} b={f.other?.max} /></TableCell>
            {measuring && <MeasureCells pen={pen} both={both} {...p} />}
            <TableCell className="hidden whitespace-nowrap py-1 text-right text-muted-foreground xl:table-cell"><LiveScale pen={pen} stage={p.stage} scales={p.scales} lang={spec.lang} /></TableCell>
            <TableCell className="py-1">
                <span className="flex justify-end">
                    {/* A finger does not drag a row: it scrolls. */}
                    <IconButton icon={ArrowUp} size="sm" className="hidden size-11 pointer-coarse:inline-flex" disabled={index === 0} label={t('trendPage.move_up', { name: pen.label })} onClick={() => p.onMove(pen.id, index - 1)} />
                    <IconButton icon={ArrowDown} size="sm" className="hidden size-11 pointer-coarse:inline-flex" disabled={index === spec.pens.length - 1} label={t('trendPage.move_down', { name: pen.label })} onClick={() => p.onMove(pen.id, index + 1)} />
                    <PenSettings pen={pen} pens={spec.pens} series={spec.theme.series} tagLine={pen.line ? undefined : p.tags.get(pen.id)?.line} scale={spec.scales[f.key]} range={f.own}
                        shown={() => drawnScale(p.scales(), pen.id)} sharesScale={f.shares}
                        onChange={c => p.onPen(pen.id, c)} onScale={m => p.onScale(f.key, m)} />
                    <IconButton icon={Trash2} size="sm" className="pointer-coarse:size-11" label={t('trendPage.remove_pen', { name: pen.label })} onClick={() => p.onRemove(pen.id)} />
                </span>
            </TableCell>
        </>
    );
}

/** A figure of the window, and under it the one of the other period. */
function Pair({ a, b }: { a: string; b?: string }) {
    const { t } = useTranslation();
    return <>{a}{b !== undefined && <span className="block text-xs text-muted-foreground" title={t('trendPage.other_period')}>{b}</span>}</>;
}

function MeasureCells({ pen, both, ...p }: PenTableProps & { pen: ChartPen; both: boolean }) {
    useStage(p.stage, false, 1000);
    const m = measured(p, pen);
    return (
        <>
            <TableCell className={figureOf(m.a)}>{m.a}</TableCell>
            <TableCell className={figureOf(m.b)}>{m.b}</TableCell>
            {both && <TableCell className={figureOf(m.delta, 'font-semibold')}>{m.delta}</TableCell>}
            {both && <TableCell className={figureOf(m.slope)}>{m.slope === NONE ? NONE : <>{m.slope}<span className="text-muted-foreground"> {pen.tag.unit}/h</span></>}</TableCell>}
            {both && <TableCell className={figureOf(m.average)}>{m.average}</TableCell>}
        </>
    );
}
