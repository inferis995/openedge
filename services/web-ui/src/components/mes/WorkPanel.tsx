// The work at the machine as the operator panel shows it, for an order and
// for an operation alike: the state in letters that read from two metres,
// what is being made, the pieces, and buttons for a gloved hand.
import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import { PiecesDialog, useScrapReasons, type PiecesAsk } from '@/components/mes/PiecesDialog';
import { Button } from '@/components/ui/button';
import { RangeBar } from '@/components/ui/range-bar';
import { fmtNum, pct } from '@/lib/mesFormat';
import type { EntryDetails } from '@/lib/quantityEntry';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

const EDGE: Record<StatusTone, string> = {
    good: 'border-l-signal-good',
    warning: 'border-l-signal-warning bg-status-warning/10',
    critical: 'border-l-signal-critical bg-status-critical/8',
    info: 'border-l-signal-info',
    neutral: 'border-l-signal-neutral',
};
const LAMP: Record<StatusTone, string> = {
    good: 'bg-signal-good', warning: 'bg-signal-warning', critical: 'bg-signal-critical', info: 'bg-signal-info', neutral: 'bg-signal-neutral',
};

/** A button to press standing up. */
export const BIG = 'h-16 px-6 text-xl max-sm:px-3 max-sm:text-lg';

export function WorkPanel({ id, tone, state, title, subtitle, actions, children }: {
    /** Of the heading, which names the section. */
    id: string;
    tone: StatusTone;
    state: string;
    title: ReactNode;
    subtitle?: ReactNode;
    actions?: ReactNode;
    children: ReactNode;
}) {
    return (
        <section aria-labelledby={id} className="overflow-hidden rounded-lg border bg-card">
            <div className={cn('flex flex-wrap items-center justify-between gap-x-8 gap-y-4 border-l-8 px-4 py-4 sm:px-5', EDGE[tone])}>
                <div className="min-w-0 grow basis-64">
                    <p className="flex items-center gap-3 text-4xl font-semibold leading-tight">
                        <span aria-hidden className={cn('size-6 shrink-0 rounded-full', LAMP[tone])} />{state}
                    </p>
                    <h2 id={id} className="mt-2 break-words text-2xl font-semibold">{title}</h2>
                    {subtitle && <p className="text-lg text-muted-foreground">{subtitle}</p>}
                </div>
                {actions}
            </div>
            <div className="divide-y border-t">{children}</div>
        </section>
    );
}

/** The good pieces against those to make, and next to them the order's other figures. */
export function PieceCount({ good, quantity, uom, progress, children }: {
    good: number; quantity: number; uom?: string; progress: number;
    children: ReactNode;
}) {
    const { t } = useTranslation();
    return (
        <div className="flex flex-wrap items-end gap-x-10 gap-y-5 px-4 py-5 sm:px-5">
            <div className="min-w-0 grow basis-80">
                <p className="text-lg text-muted-foreground">{t('mes.orders.good')}</p>
                <p className="flex flex-wrap items-baseline gap-x-3">
                    <span className="text-6xl font-semibold leading-none">{fmtNum(good)}</span>
                    <span className="text-xl text-muted-foreground">{t('vx.panel.of', { total: fmtNum(quantity) })} {uom}</span>
                </p>
                <div className="mt-4 flex items-center gap-4">
                    <RangeBar value={progress} label={t('mes.orders.progress')} className="h-4" />
                    <span className="shrink-0 text-xl font-semibold">{pct(progress)}<span className="text-base font-medium text-muted-foreground"> %</span></span>
                </div>
            </div>
            <dl className="flex flex-wrap gap-x-10 gap-y-4">{children}</dl>
        </div>
    );
}

export function PanelFigure({ label, value, unit }: { label: ReactNode; value: ReactNode; unit?: ReactNode }) {
    return (
        <div>
            <dt className="flex items-center text-base text-muted-foreground">{label}</dt>
            <dd className="text-3xl font-semibold leading-tight">{value}{unit && <span className="ml-1 text-base font-medium text-muted-foreground">{unit}</span>}</dd>
        </div>
    );
}

/** One press, one, five or ten pieces: the good ones on the left, the scrap apart on the right, any other quantity on
 * a keypad. The scrap asks why, where the plant has its reasons. */
export function CountButtons({ good, scrap, disabled, title, uom, onCount }: {
    good: number[]; scrap: number[]; disabled: boolean;
    /** Whose pieces, and their unit: the keypad says them. */
    title: string; uom?: string;
    onCount: (good: number, scrap: number, details?: EntryDetails) => void;
}) {
    const { t } = useTranslation();
    const [ask, setAsk] = useState<PiecesAsk | null>(null);
    const { data: reasons = [] } = useScrapReasons();
    const row = 'grid flex-1 grid-flow-col auto-cols-fr gap-3';
    return (
        <div className="space-y-3">
        <div className="flex gap-3 max-sm:flex-col sm:gap-8">
            <div className={row}>
                {good.map((n) => (
                    <Button key={n} variant="outline" className={BIG} disabled={disabled} onClick={() => onCount(n, 0)}>+{n} {t('mes.orders.good').toLowerCase()}</Button>
                ))}
            </div>
            <div className={row}>
                {scrap.map((n) => (
                    <Button key={n} variant="outline" className={BIG} disabled={disabled} onClick={() => (reasons.length > 0 ? setAsk({ kind: 'scrap', quantity: n }) : onCount(0, n))}>+{n} {t('mes.orders.scrap').toLowerCase()}</Button>
                ))}
            </div>
        </div>
        <Button variant="outline" className={cn(BIG, 'w-full')} disabled={disabled} onClick={() => setAsk({ kind: 'good' })}>{t('prod.pieces.other')}</Button>
        <PiecesDialog ask={ask} title={title} uom={uom} busy={disabled} onClose={() => setAsk(null)} onEnter={onCount} />
        </div>
    );
}
