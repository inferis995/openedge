import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEHistoryPoint, type OEEOverview, type OEESnapshot } from '@/api/dashboard';
import { ChevronRight } from '@/components/icons';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { ErrorState } from '@/components/ui/page-state';
import { MiniColumns } from '@/components/ui/range-bar';
import { dayOf, formatMinutes, formatNumber, formatPercent, OEE_REFERENCE, partlyChecked } from '@/lib/oee';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { OEETable, type OEELine } from './OEETable';

const Pair = ({ label, children }: { label: ReactNode; children: ReactNode }) => (
    <div className="flex items-baseline justify-between gap-3">
        <dt className="text-muted-foreground">{label}</dt>
        <dd className="text-right font-medium">{children}</dd>
    </div>
);

/** The OEE on the dashboard: every line over its window, all of them together, and the last seven days. */
export function OEEPanel({ overview, error, onRetry }: { overview?: OEEOverview | null; error?: string; onRetry?: () => void }) {
    const { t, i18n } = useTranslation();
    const profiles = overview?.mode === 'profiles' ? overview.profiles ?? [] : [];
    const total = overview?.mode === 'legacy' ? overview.legacy : overview?.rollup;
    if (!total && profiles.length === 0 && !error) return null;

    const lines: OEELine[] = [
        ...(total ? [{ key: 'total', name: t(profiles.length > 0 ? 'oee.all_lines' : 'oee.plant'), o: total, strong: true }] : []),
        ...profiles.map((p) => ({ key: String(p.profile_id), name: p.name, detail: p.area_name, o: p.snapshot })),
    ];
    // 0: every line has a window of its own.
    const hours = (total?.window_minutes ?? 0) / 60;
    const target = total?.target;
    const targets = new Set(lines.map((l) => l.o.target));

    return (
        <Card>
            <CardHeader className="flex-row items-center justify-between gap-3 space-y-0">
                <CardTitle>{hours > 0 ? t('oee.panel_title', { count: hours, hours: formatNumber(hours, Number.isInteger(hours) ? 0 : 1, i18n.language) }) : 'OEE'}</CardTitle>
                <Link to="/oee-profiles" className="inline-flex shrink-0 items-center gap-0.5 text-sm font-medium text-primary hover:underline max-sm:min-h-10">
                    {t('oee.configure')}<ChevronRight size={16} />
                </Link>
            </CardHeader>
            {lines.length === 0
                ? <CardContent><ErrorState title={t('oee.panel_error')} error={error} onRetry={onRetry} className="py-6" /></CardContent>
                : (
                    <CardContent className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_18rem]">
                        <div>
                            <OEETable lines={lines} />
                            <p className="mt-3 text-xs text-muted-foreground">
                                {target === undefined ? t('oee.notch_reference', { value: OEE_REFERENCE })
                                    : targets.size === 1 ? t('oee.notch_target', { value: formatPercent(target, Number.isInteger(target) ? 0 : 1, i18n.language) })
                                        : t('oee.notch_targets')}
                            </p>
                            {overview?.mode === 'legacy' && (
                                <p className="mt-1 text-xs text-muted-foreground">
                                    {t('oee.no_profiles')} <Link to="/oee-profiles" className="font-medium text-primary underline underline-offset-2">{t('oee.create_profiles')}</Link>
                                </p>
                            )}
                        </div>
                        <div className="xl:border-l xl:pl-6">
                            <LastDays target={target ?? OEE_REFERENCE} />
                            {total && <Amounts o={total} />}
                        </div>
                    </CardContent>
                )}
        </Card>
    );
}

/** What makes the percentages up: the time stopped, the pieces. */
function Amounts({ o }: { o: OEESnapshot }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    if (o.unplanned) return null;
    const checked = partlyChecked(o);
    const good = formatNumber(o.pieces_good, 0, lang);
    return (
        <dl className="mt-4 space-y-1 text-sm">
            {o.known_minutes > 0 && <Pair label={t('oee.downtime')}>{formatMinutes(o.downtime_minutes, lang)}</Pair>}
            {o.pieces_produced !== null && <Pair label={t('oee.pieces_produced')}>{formatNumber(o.pieces_produced, 0, lang)}</Pair>}
            {o.pieces_good !== null && <Pair label={t('oee.pieces_good')}>{checked === null ? good : t('oee.good_of', { good, checked: formatNumber(checked, 0, lang) })}</Pair>}
        </dl>
    );
}

function LastDays({ target }: { target: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const org = useNavigationStore((s) => s.selectedOrgId);
    const { data, isError, error, refetch } = useQuery({
        queryKey: ['oee-history', org],
        queryFn: ({ signal }) => oeeApi.history(signal),
        refetchInterval: 5 * 60_000,
        placeholderData: keepPreviousData,
    });
    const told = (d: OEEHistoryPoint) => {
        if (d.unplanned) return t('oee.why_off_shift');
        if (d.oee === null) return t('oee.why_no_data');
        const known = d.coverage !== null && d.coverage < 95 ? `, ${t('oee.remark_coverage', { value: formatPercent(d.coverage, 0, lang) }).toLowerCase()}` : '';
        return `${formatPercent(d.oee, 1, lang)}${known}`;
    };
    return (
        <>
            <p className="mb-2 text-sm font-medium">{t('oee.last_7_days')}</p>
            {isError && !data
                ? <ErrorState error={error} onRetry={() => void refetch()} className="py-4" />
                : (
                    <MiniColumns height={112} max={100} target={target} format={(v) => formatNumber(v, 0, lang)}
                        items={(data ?? []).map((d) => ({
                            key: d.date, label: dayOf(d.date, lang, { weekday: 'short' }), value: d.oee,
                            title: `${dayOf(d.date, lang, { dateStyle: 'medium' })}: ${told(d)}`,
                        }))} />
                )}
        </>
    );
}
