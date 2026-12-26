import { useEffect, useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { oeeApi, type OEEProfileSnapshot, type OEESnapshot } from '@/api/dashboard';
import { WallScreen } from '@/components/WallScreen';
import { Factor, NoOEE, OEERemarks } from '@/components/oee/figures';
import { ErrorState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { factorSource, formatNumber, formatPercent, MISSING, OEE_FACTORS, oeeTone, pagesOf, whyNoOee, windowHours, worstFactor } from '@/lib/oee';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The OEE of the plant on a wall screen: the whole on the left, one line at a
// time on the right, the list of all of them below. Nobody touches it.

const REFRESH_MS = 30_000;
/** How long each line stays. */
const TURN_MS = 10_000;
/** How many lines the list below shows at once: one row of them where the screen is wide and not high. */
const ROW = 4, ROWS = 12;
const listed = () => (window.innerWidth >= 1024 && window.innerHeight < 1000 ? ROW : ROWS);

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
    const lines = data?.profiles ?? [];
    useEvery(TURN_MS, lines.length > 1, () => setTurn((n) => n + 1));
    useEvery(60_000, true, () => setNight(isNight()));
    const total = data?.rollup ?? data?.legacy;
    const at = lines.length > 0 ? turn % lines.length : 0;
    const current: OEEProfileSnapshot | undefined = lines[at];
    const clock = new Date(dataUpdatedAt).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' });

    return (
        <WallScreen title={t('oeeKiosk.title')} night={night} exitTo="/"
            aside={dataUpdatedAt > 0 && (
                <span className={cn('text-sm', isError ? 'font-medium text-status-warning' : 'text-muted-foreground max-sm:hidden')}>
                    {t(isError ? 'oeeKiosk.stale' : 'oeeKiosk.updated', { at: clock })}
                </span>
            )}>
            {total ? (
                <>
                    <div className="grid flex-1 rounded-md border bg-card lg:grid-cols-2 max-lg:divide-y lg:divide-x">
                        <Reading name={t(lines.length > 0 ? 'oee.all_lines' : 'oeeKiosk.plant')} o={total}
                            place={total.window_minutes > 0 ? t('oeeProfiles.last_hours', windowHours(total.window_minutes, i18n.language)) : undefined} />
                        {current
                            ? <Reading key={current.profile_id} name={current.name} place={current.area_name} o={current.snapshot} />
                            : <p className="m-auto p-8 text-center text-2xl text-muted-foreground">{t('oeeKiosk.no_lines')}</p>}
                    </div>
                    {lines.length > 1 && <Lines lines={lines} at={at} />}
                </>
            ) : isPending ? <p className="m-auto text-2xl text-muted-foreground" aria-busy="true">{t('oeeKiosk.loading')}</p>
                : isError ? <ErrorState title={t('oeeKiosk.error')} error={error} onRetry={() => void refetch()} className="m-auto" />
                    : <p className="m-auto text-2xl text-muted-foreground">{t('oeeKiosk.no_lines')}</p>}
        </WallScreen>
    );
};

const below = (o: OEESnapshot) => oeeTone(o.oee, o.target) === 'warning';

/** Every line with its OEE, the one on screen outlined; more than fit are shown a page at a time. */
function Lines({ lines, at }: { lines: OEEProfileSnapshot[]; at: number }) {
    const { t, i18n } = useTranslation();
    const per = listed();
    const pages = pagesOf(lines, per);
    const page = Math.floor(at / per);
    return (
        <div className="mt-4 flex shrink-0 gap-x-6 gap-y-2 max-lg:flex-col lg:mt-6 lg:items-center">
            <ol className={cn('min-w-0 flex-1 gap-2', per === ROW ? 'grid auto-cols-[minmax(0,1fr)] grid-flow-col' : 'flex flex-wrap')}>
                {pages[page].map((p, i) => {
                    const on = i === at % per;
                    return (
                        <li key={p.profile_id} aria-current={on || undefined}
                            className={cn('flex min-w-0 flex-1 basis-52 items-baseline justify-between gap-4 whitespace-nowrap rounded-sm border bg-card px-4 py-2 text-lg lg:basis-72',
                                on ? 'border-foreground' : 'text-muted-foreground')}>
                            <span className="truncate">{p.name}</span>
                            <span className={cn('font-semibold', below(p.snapshot) && 'text-status-warning')}>{formatPercent(p.snapshot.oee, 0, i18n.language)}</span>
                        </li>
                    );
                })}
            </ol>
            {pages.length > 1 && <p className="shrink-0 text-right text-lg text-muted-foreground">{t('oeeKiosk.page', { n: page + 1, of: pages.length })}</p>}
        </div>
    );
}

/** One OEE and the three factors it is made of. It is closer together on a screen that is not high, such as a tablet or a 720p television. */
function Reading({ name, place, o }: { name: string; place?: string; o: OEESnapshot }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const why = whyNoOee(o);
    const low = below(o);
    const worst = worstFactor(o);
    return (
        <section className="flex min-w-0 flex-col justify-between gap-6 p-6 lg:p-10 [@media(max-height:850px)]:lg:gap-3 [@media(max-height:850px)]:lg:p-6">
            <div>
                <h2 className="truncate text-3xl font-semibold lg:text-4xl [@media(max-height:850px)]:lg:text-3xl">{name}</h2>
                <p className="mt-1 truncate text-xl text-muted-foreground">{place || '\u00a0'}</p>
            </div>
            <div className="flex flex-col items-start gap-4 [@media(max-height:850px)]:lg:gap-3">
                <p className={cn('text-[clamp(6rem,min(15vw,24vh),15rem)] font-semibold leading-[0.8] tracking-tight [@media(max-height:850px)]:lg:text-[min(15vw,20vh)]',
                    low && 'text-status-warning', o.oee === null && 'text-muted-foreground')}>
                    {o.oee === null ? MISSING : <>{formatNumber(o.oee, 0, lang)}<span className="ml-2 text-[0.4em] font-normal text-muted-foreground">%</span></>}
                </p>
                {why
                    ? <StatusBadge tone="neutral" className="px-3 py-1 text-xl"><NoOEE o={o} /></StatusBadge>
                    : o.target !== undefined && (
                        <StatusBadge tone={low ? 'warning' : 'good'} className="px-3 py-1 text-xl">
                            {t(low ? 'oeeKiosk.below_target' : 'oeeKiosk.on_target', { value: formatPercent(o.target, Number.isInteger(o.target) ? 0 : 1, lang) })}
                        </StatusBadge>
                    )}
            </div>
            <div className="space-y-4 lg:space-y-5 [@media(max-height:850px)]:lg:space-y-2.5">
                {/* Without factors their room stays, and so does that for two remarks: the readings side by side stay in line. */}
                <dl className={cn('space-y-4 lg:space-y-5 [@media(max-height:850px)]:lg:space-y-2.5', (why === 'off_shift' || why === 'not_set') && 'max-lg:hidden lg:invisible')}>
                    {OEE_FACTORS.map((f) => {
                        const value = o[f];
                        return (
                            <div key={f}>
                                <div className="flex items-baseline justify-between gap-4">
                                    <dt className="text-xl text-muted-foreground">{t(`oee.${f}`)}</dt>
                                    <dd className={value === null ? 'text-xl' : 'text-3xl'}><Factor value={value} source={factorSource(o, f)} worst={worst === f} plain /></dd>
                                </div>
                                <div className="mt-1.5 h-3 bg-muted">
                                    {value !== null && <div className="h-full bg-chart-1" style={{ width: `${Math.min(100, Math.max(0, value))}%` }} />}
                                </div>
                            </div>
                        );
                    })}
                </dl>
                <div className="lg:min-h-14 [@media(max-height:850px)]:lg:min-h-7"><OEERemarks o={o} className="text-lg" /></div>
            </div>
        </section>
    );
}

export default OEEKioskPage;
