// The risk matrix of IEC 62443-3-2 (docs/modules/OT_RISK.md): likelihood by
// impact, one hue darker as the risk grows, how many risks sit in each cell.
import { Fragment } from 'react';
import { useTranslation } from 'react-i18next';
import type { HeatCell, Scales } from '@/api/otIdsRisk';
import { bandOf, HEAT_CLASS, level4 } from '@/lib/otIdsRisk';
import { cn } from '@/lib/utils';

export interface PickedCell { view: 'inherent' | 'residual'; likelihood: number; impact: number }

/** A score with its place on the matrix: the hue of its band, the figure, the band's name. */
export function RiskScore({ score, scales, className }: { score: number; scales: Scales; className?: string }) {
    const { i18n } = useTranslation();
    const band = bandOf(scales, score);
    return (
        <span className={cn('inline-flex items-center gap-2 whitespace-nowrap', className)}>
            <span aria-hidden className={cn('size-3.5 shrink-0 rounded-[2px] border', HEAT_CLASS[level4(scales, score)])} />
            <span className="min-w-[2ch] text-right font-semibold">{score}</span>
            {band && <span className="text-muted-foreground">{(i18n.language.startsWith('en') ? band.name.en : band.name.it) || band.name.it}</span>}
        </span>
    );
}

export function RiskMatrix({ view, cells, scales, title, picked, onPick, className }: {
    view: PickedCell['view'];
    cells: HeatCell[][];
    scales: Scales;
    title: string;
    picked: PickedCell | null;
    onPick: (c: PickedCell | null) => void;
    className?: string;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const over = (c?: HeatCell) => !!c && c.score > scales.tolerable;
    return (
        <figure className={cn('min-w-0', className)}>
            <figcaption className="mb-2 text-sm font-semibold">{title}</figcaption>
            <div role="table" aria-label={title} className="grid grid-cols-[minmax(4.5rem,auto)_repeat(5,minmax(0,1fr))] text-sm">
                {cells.map((row, i) => (
                    <div role="row" key={row[0]?.likelihood ?? i} className="contents">
                        <div role="rowheader" className="flex items-center justify-end gap-2 pr-2.5 text-right text-xs leading-tight">
                            <span>{scales.likelihood.find((l) => l.level === row[0]?.likelihood)?.name[lang]}</span>
                            <span className="text-sm text-muted-foreground">{row[0]?.likelihood}</span>
                        </div>
                        {row.map((c, j) => {
                            const on = picked?.view === view && picked.likelihood === c.likelihood && picked.impact === c.impact;
                            const cls = cn('grid h-11 place-items-center border-b border-r border-card text-lg font-semibold', HEAT_CLASS[level4(scales, c.score)],
                                // The tolerable level is a line across the matrix, on the side where a risk is too high.
                                over(c) && !over(row[j - 1]) && 'border-l-2 border-l-foreground', over(c) && !over(cells[i + 1]?.[j]) && 'border-b-2 border-b-foreground');
                            const name = t('otrisk.cell', { l: c.likelihood, i: c.impact, score: c.score, count: c.count });
                            return (
                                <div role="cell" key={c.impact} className="contents">
                                    {c.count > 0 ? (
                                        <button type="button" aria-pressed={on} aria-label={name} title={`${name}: ${c.risks.join(', ')}`}
                                            onClick={() => onPick(on ? null : { view, likelihood: c.likelihood, impact: c.impact })}
                                            className={cn(cls, 'cursor-pointer hover:ring-2 hover:ring-inset hover:ring-foreground/40 focus-visible:-outline-offset-2', on && 'ring-3 ring-inset ring-foreground hover:ring-3 hover:ring-foreground')}>{c.count}</button>
                                    ) : <div className={cls} title={name}><span className="sr-only">0</span></div>}
                                </div>
                            );
                        })}
                    </div>
                ))}
                <div aria-hidden className="pr-2.5 pt-1 text-right text-xs text-muted-foreground">{t('otrisk.likelihood')}</div>
                {(cells[0] ?? []).map((c) => <div key={c.impact} aria-hidden className="pt-1 text-center text-muted-foreground">{c.impact}</div>)}
                <div />
                <div aria-hidden className="col-span-5 text-center text-xs text-muted-foreground">{t('otrisk.impact')}</div>
            </div>
        </figure>
    );
}

/** What the hues and the line mean. */
export function MatrixLegend({ scales, className }: { scales: Scales; className?: string }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    return (
        <div className={cn('flex flex-wrap items-center gap-x-5 gap-y-1.5 text-xs text-muted-foreground', className)}>
            {scales.bands.map((b, i) => (
                <Fragment key={b.key}>
                    <span className="inline-flex items-center gap-1.5">
                        <span aria-hidden className={cn('size-3.5 rounded-[2px] border', HEAT_CLASS[level4(scales, b.max)])} />
                        {b.name[lang] || b.name.it} {t('otrisk.range', { from: i === 0 ? 1 : scales.bands[i - 1].max + 1, to: b.max })}
                    </span>
                </Fragment>
            ))}
            <span className="inline-flex items-center gap-1.5"><span aria-hidden className="h-0.5 w-5 bg-foreground" />{t('otrisk.tolerable', { n: scales.tolerable })}</span>
        </div>
    );
}
