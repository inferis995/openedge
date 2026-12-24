import { useTranslation } from 'react-i18next';
import type { OEEFactor, OEESnapshot, OEESource } from '@/api/dashboard';
import { formatNumber, formatPercent, MISSING, oeeRemarks, whyNoOee } from '@/lib/oee';
import { cn } from '@/lib/utils';

/** The OEE as a figure, its sign smaller; a dash when it is not known. */
export function OEEFigure({ value, decimals = 1, className }: { value: number | null; decimals?: number; className?: string }) {
    const { i18n } = useTranslation();
    if (value === null) return <span className={cn('font-semibold text-muted-foreground', className)}>{MISSING}</span>;
    return (
        <span className={cn('whitespace-nowrap font-semibold', className)}>
            {formatNumber(value, decimals, i18n.language)}<span className="ml-0.5 text-[0.7em] font-medium text-muted-foreground">%</span>
        </span>
    );
}

/** One of the three factors, or in a word why it is not there. `plain`: the figure alone, where nobody can ask for more. */
export function Factor({ value, source, worst = false, plain = false }: { value: number | null; source?: OEESource; worst?: boolean; plain?: boolean }) {
    const { t, i18n } = useTranslation();
    if (value === null) {
        if (source !== 'none' && source !== 'no-data') return <span className="text-muted-foreground">{MISSING}</span>;
        const key = source === 'none' ? 'oee.not_measured' : 'oee.no_data';
        return <span className="text-muted-foreground" title={t(`${key}_hint`)}>{t(key)}</span>;
    }
    const guessed = source === 'values' || source === 'alarms';
    return (
        <span className={cn(worst ? 'font-semibold' : 'text-muted-foreground')} title={guessed ? t(`oee.source_${source}_hint`) : undefined}>
            {formatPercent(value, 0, i18n.language)}
            {guessed && !plain && <span className="font-normal text-muted-foreground"> {t('oee.estimated')}</span>}
        </span>
    );
}

export const factorSource = (o: OEESnapshot, f: OEEFactor): OEESource => o[`${f}_source`];

/** In place of the figures, when there are none: off shift, nothing set to measure them with, nothing read. */
export function NoOEE({ o }: { o: OEESnapshot }) {
    const { t } = useTranslation();
    const why = whyNoOee(o);
    return why && <>{t(`oee.why_${why}`)}</>;
}

/** What has to be known with the figures of a line: how much of its time is, and what does not add up. */
export function OEERemarks({ o, className }: { o: OEESnapshot; className?: string }) {
    const { t, i18n } = useTranslation();
    const remarks = oeeRemarks(o);
    if (remarks.length === 0) return null;
    return (
        <div className={cn('text-xs text-muted-foreground', className)}>
            {remarks.map((r) => <p key={r}>{t(`oee.remark_${r}`, { value: formatPercent(o.coverage, 0, i18n.language) })}</p>)}
        </div>
    );
}
