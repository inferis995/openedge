import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Eye, EyeOff, Trash2 } from '@/components/icons';
import { IconButton } from '@/components/ui/icon-button';
import { NONE } from '@/lib/trendFormat';
import { cn } from '@/lib/utils';
import { PenStroke } from './chart/PenStroke';
import { colorOf, type ChartPen } from './chart/scene';
import { useStage } from './chart/useStage';
import { LiveScale, LiveValue } from './LiveValue';
import { drawnScale, measured, penFigures } from './penFigures';
import { PenSettings } from './PenSettings';
import type { PenTableProps } from './PenTable';

/** The pen table on a phone: what a row holds, in three lines. */
export function PenCards(p: PenTableProps) {
    const { t } = useTranslation();
    return (
        <ul aria-label={t('trendPage.pens')} className="divide-y">
            {p.spec.pens.map((pen, i) => <PenCard key={pen.id} {...p} pen={pen} index={i} />)}
        </ul>
    );
}

function PenCard({ pen, index, ...p }: PenTableProps & { pen: ChartPen; index: number }) {
    const { t } = useTranslation();
    const { spec } = p, f = penFigures(p, pen);
    return (
        <li className="py-3">
            <div className="flex items-start gap-2">
                <PenStroke color={colorOf(spec.theme, pen.slot)} slot={pen.slot} width={pen.width + 1} className={cn('mt-1.5', pen.hidden && 'opacity-30')} />
                <div className="min-w-0 flex-1">
                    <p className={cn('break-words font-medium', pen.hidden && 'text-muted-foreground')}>{pen.label}</p>
                    <p className="truncate text-xs text-muted-foreground">{p.paths(pen.id)}</p>
                </div>
                <span className="shrink-0 text-right font-semibold"><LiveValue pen={pen} stage={p.stage} spec={spec} /></span>
            </div>
            {!f.state && (
                <dl className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-sm">
                    <Figure name={t('trendPage.col_min')} value={f.window.min} other={f.other?.min} />
                    <Figure name={t('trendPage.col_average')} value={f.window.average} other={f.other?.average} />
                    <Figure name={t('trendPage.col_max')} value={f.window.max} other={f.other?.max} />
                    <Figure name={t('trendPage.col_scale')} value={<LiveScale pen={pen} stage={p.stage} scales={p.scales} lang={spec.lang} />} />
                </dl>
            )}
            {(p.measure.a !== null || p.measure.b !== null) && <Measured {...p} pen={pen} />}
            <div className="mt-1 flex">
                <IconButton icon={pen.hidden ? EyeOff : Eye} className="size-11" aria-pressed={!pen.hidden}
                    label={t(pen.hidden ? 'trendPage.show_pen' : 'trendPage.hide_pen', { name: pen.label })} onClick={() => p.onPen(pen.id, { hidden: !pen.hidden })} />
                <IconButton icon={ArrowUp} className="ml-auto size-11" disabled={index === 0} label={t('trendPage.move_up', { name: pen.label })} onClick={() => p.onMove(pen.id, index - 1)} />
                <IconButton icon={ArrowDown} className="size-11" disabled={index === spec.pens.length - 1} label={t('trendPage.move_down', { name: pen.label })} onClick={() => p.onMove(pen.id, index + 1)} />
                <PenSettings pen={pen} pens={spec.pens} series={spec.theme.series} tagLine={pen.line ? undefined : p.tags.get(pen.id)?.line} scale={spec.scales[f.key]} range={f.own}
                    shown={() => drawnScale(p.scales(), pen.id)} sharesScale={f.shares}
                    onChange={c => p.onPen(pen.id, c)} onScale={m => p.onScale(f.key, m)} />
                <IconButton icon={Trash2} className="size-11" label={t('trendPage.remove_pen', { name: pen.label })} onClick={() => p.onRemove(pen.id)} />
            </div>
        </li>
    );
}

function Measured({ pen, ...p }: PenTableProps & { pen: ChartPen }) {
    const { t } = useTranslation();
    useStage(p.stage, false, 1000);
    const m = measured(p, pen), both = p.measure.a !== null && p.measure.b !== null;
    return (
        <dl className="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-sm">
            <Figure name="A" value={m.a} />
            <Figure name="B" value={m.b} />
            {both && <Figure name={t('trendPage.col_delta')} value={m.delta} />}
            {both && <Figure name={t('trendPage.col_slope')} value={m.slope === NONE ? NONE : `${m.slope} ${pen.tag.unit}/h`} />}
            {both && <Figure name={t('trendPage.col_between')} value={m.average} />}
        </dl>
    );
}

function Figure({ name, value, other }: { name: string; value: ReactNode; other?: string }) {
    return (
        <div className="flex gap-1.5">
            <dt className="text-muted-foreground">{name}</dt>
            <dd className={cn(value === NONE && 'text-muted-foreground')}>{value}{other !== undefined && <span className="text-xs text-muted-foreground"> ({other})</span>}</dd>
        </div>
    );
}
