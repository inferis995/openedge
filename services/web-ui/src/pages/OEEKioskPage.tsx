import { useEffect, useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEProfileSnapshot, type OEESnapshot } from '@/api/dashboard';
import { ArrowLeft } from '@/components/icons';
import { Factor, NoOEE, OEEFigure, OEERemarks } from '@/components/oee/figures';
import { ErrorState } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { factorSource, formatPercent, OEE_FACTORS, OEE_REFERENCE, oeeTone, pagesOf, whyNoOee, worstFactor } from '@/lib/oee';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The OEE on a screen hung in the shop: read from ten metres, nobody touches it.

const REFRESH_MS = 30_000;
/** How long the lines of a page stay, when there are more than fit. */
const TURN_MS = 12_000;
const LINES = 5;

/** Dark when the lights of the shop are off. */
const isNight = () => {
    const h = new Date().getHours();
    return h >= 20 || h < 7;
};

function useEvery(ms: number, on: boolean, tick: () => void) {
    useEffect(() => {
        if (!on) return;
        const id = setInterval(tick, ms);
        return () => clearInterval(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [ms, on]);
}

const OEEKioskPage = () => {
    const { t, i18n } = useTranslation();
    const org = useNavigationStore((s) => s.selectedOrgId);
    const [night, setNight] = useState(isNight);
    const [turn, setTurn] = useState(0);
    const { data, isPending, isError, error, refetch, dataUpdatedAt } = useQuery({
        queryKey: ['oee-now', org],
        queryFn: ({ signal }) => oeeApi.snapshot(signal),
        refetchInterval: REFRESH_MS,
        // A television has no focus: it goes on all the same.
        refetchIntervalInBackground: true,
        placeholderData: keepPreviousData,
    });
    const pages = pagesOf(data?.profiles ?? [], LINES);
    useEvery(TURN_MS, pages.length > 1, () => setTurn((n) => n + 1));
    useEvery(60_000, true, () => setNight(isNight()));
    const total = data?.rollup ?? data?.legacy;
    const page = pages.length > 0 ? turn % pages.length : 0;
    const clock = new Date(dataUpdatedAt).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' });

    return (
        <div className={cn(night && 'dark')}>
            <main className="flex min-h-screen flex-col gap-6 bg-background p-6 text-foreground lg:h-screen lg:gap-8 lg:p-10">
                <header className="flex items-baseline justify-between gap-4">
                    <h1 className="text-3xl font-semibold lg:text-4xl">OEE{total && total.window_minutes > 0 && <span className="font-normal text-muted-foreground">, {t('oeeProfiles.last_hours', { count: total.window_minutes / 60 }).toLowerCase()}</span>}</h1>
                    <div className="flex items-center gap-6 text-lg text-muted-foreground">
                        {dataUpdatedAt > 0 && <span className={cn(isError && 'font-medium text-status-warning')}>{t(isError ? 'oeeKiosk.stale' : 'oeeKiosk.updated', { at: clock })}</span>}
                        <Link to="/" className="inline-flex items-center gap-1.5 hover:text-foreground"><ArrowLeft size={20} /> {t('oeeKiosk.exit')}</Link>
                    </div>
                </header>
                {total
                    ? (
                        <div className="grid min-h-0 flex-1 gap-6 lg:grid-cols-12 lg:gap-8">
                            <Total o={total} />
                            {pages.length > 0
                                ? (
                                    <section className="flex min-h-0 flex-col rounded-lg border bg-card px-6 lg:col-span-7 lg:px-8">
                                        <ul className="flex flex-1 flex-col divide-y">
                                            {pages[page].map((p) => <Line key={p.profile_id} p={p} alone={data?.profiles?.length === 1} />)}
                                        </ul>
                                        {pages.length > 1 && <p className="border-t py-3 text-right text-lg text-muted-foreground">{t('oeeKiosk.page', { n: page + 1, of: pages.length })}</p>}
                                    </section>
                                )
                                : <p className="flex items-center justify-center rounded-lg border bg-card p-8 text-center text-2xl text-muted-foreground lg:col-span-7">{t('oeeKiosk.no_lines')}</p>}
                        </div>
                    )
                    : isPending
                        ? <p className="m-auto text-2xl text-muted-foreground" aria-busy="true">{t('oeeKiosk.loading')}</p>
                        : isError
                            ? <ErrorState title={t('oeeKiosk.error')} error={error} onRetry={() => void refetch()} className="m-auto" />
                            : <p className="m-auto text-2xl text-muted-foreground">{t('oeeKiosk.no_lines')}</p>}
            </main>
        </div>
    );
};

const Bar = ({ o, label, className }: { o: OEESnapshot; label: string; className?: string }) => (
    <RangeBar value={o.oee} target={o.target ?? OEE_REFERENCE} tone={oeeTone(o.oee, o.target)} label={`OEE ${label}`} className={className} />
);

/** All the lines together, as large as it gets. */
function Total({ o }: { o: OEESnapshot }) {
    const { t, i18n } = useTranslation();
    const why = whyNoOee(o);
    return (
        <section className="flex flex-col rounded-lg border bg-card p-6 lg:col-span-5 lg:p-8">
            <h2 className="text-2xl font-medium text-muted-foreground">{t('oee.all_lines')}</h2>
            <div className="flex flex-1 flex-col justify-center gap-8 py-6">
                <OEEFigure value={o.oee} className="text-8xl leading-none lg:text-9xl" />
                {why
                    ? <p className="text-2xl text-muted-foreground"><NoOEE o={o} /></p>
                    : (
                        <div className="space-y-3">
                            <Bar o={o} label={t('oee.all_lines')} className="h-6" />
                            {o.target !== undefined && <p className="text-lg text-muted-foreground">{t('oee.notch_target', { value: formatPercent(o.target, 0, i18n.language) })}</p>}
                        </div>
                    )}
            </div>
            {!o.unplanned && why !== 'not_set' && <Factors o={o} className="text-4xl" />}
            <OEERemarks o={o} className="mt-4 text-lg" />
        </section>
    );
}

function Factors({ o, className }: { o: OEESnapshot; className: string }) {
    const { t } = useTranslation();
    const worst = worstFactor(o);
    return (
        <dl className="grid grid-cols-3 gap-4">
            {OEE_FACTORS.map((f) => (
                <div key={f} className="min-w-0">
                    <dt className="truncate text-lg text-muted-foreground">{t(`oee.${f}`)}</dt>
                    <dd className={cn(o[f] === null ? 'text-xl' : className)}><Factor value={o[f]} source={factorSource(o, f)} worst={worst === f} plain /></dd>
                </div>
            ))}
        </dl>
    );
}

/** A line among the others; alone it has all the room. */
function Line({ p, alone }: { p: OEEProfileSnapshot; alone: boolean }) {
    const o = p.snapshot;
    const why = whyNoOee(o);
    return (
        <li className="flex flex-1 flex-col justify-center gap-3 py-4">
            <div className="flex items-baseline justify-between gap-6">
                <div className="min-w-0">
                    <h3 className="truncate text-3xl font-semibold">{p.name}</h3>
                    {p.area_name && <p className="truncate text-lg text-muted-foreground">{p.area_name}</p>}
                </div>
                {why ? <p className="text-xl text-muted-foreground"><NoOEE o={o} /></p> : <OEEFigure value={o.oee} className={alone ? 'text-8xl' : 'text-5xl'} />}
            </div>
            {!why && <Bar o={o} label={p.name} className="h-4" />}
            {alone && !why && <Factors o={o} className="text-4xl" />}
        </li>
    );
}

export default OEEKioskPage;
