import { useQuery } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { dashboardApi, type OEESnapshot } from '@/api/dashboard';
import { WallScreen } from '@/components/WallScreen';
import { StatusBadge } from '@/components/ui/status-badge';
import { TYPICAL } from '@/components/oee/shared';
import { cn } from '@/lib/utils';
import type { StatusTone } from '@/lib/status';

// The OEE of the plant on a wall screen: the whole on the left, one machine or
// line at a time on the right, the list of all of them below.

const REFRESH_MS = 30_000;
const ROTATE_MS = 10_000;

const WORLD_CLASS = 85;
const POOR = 40;

/** Good is quiet: only what is under the usual level takes a colour. */
const band = (v: number): { key: string; tone: StatusTone; text: string; bar: string } => {
    if (v >= WORLD_CLASS) return { key: 'band_world_class', tone: 'good', text: '', bar: 'bg-chart-1' };
    if (v >= TYPICAL) return { key: 'band_typical', tone: 'neutral', text: '', bar: 'bg-chart-1' };
    if (v >= POOR) return { key: 'band_improve', tone: 'warning', text: 'text-status-warning', bar: 'bg-signal-warning' };
    return { key: 'band_critical', tone: 'critical', text: 'text-status-critical', bar: 'bg-signal-critical' };
};

const isNightTime = (): boolean => {
    const h = new Date().getHours();
    return h >= 20 || h < 7;
};

export default function OEEKioskPage() {
    const { t, i18n } = useTranslation();
    const [profileIdx, setProfileIdx] = useState(0);
    const [night, setNight] = useState(isNightTime());

    const { data } = useQuery({
        queryKey: ['kiosk-dashboard'],
        queryFn: dashboardApi.overview,
        refetchInterval: REFRESH_MS,
        placeholderData: (prev) => prev,
    });

    useEffect(() => {
        const profiles = data?.oee?.profiles ?? [];
        if (profiles.length <= 1) return;
        const id = setInterval(() => setProfileIdx((i) => (i + 1) % profiles.length), ROTATE_MS);
        return () => clearInterval(id);
    }, [data?.oee?.profiles]);

    useEffect(() => {
        const id = setInterval(() => setNight(isNightTime()), 60_000);
        return () => clearInterval(id);
    }, []);

    const overview = data?.oee;
    const profiles = overview?.profiles ?? [];
    const rollup = overview?.rollup ?? overview?.legacy;
    const current = profiles.length > 0 ? profiles[profileIdx % profiles.length] : null;

    return (
        <WallScreen title={t('oeeKiosk.title')} night={night} exitTo="/"
            aside={data && (
                <span className="text-sm text-muted-foreground max-sm:hidden">
                    {t('oeeKiosk.updated', { time: new Date(data.generated_at).toLocaleTimeString(i18n.language) })}
                </span>
            )}>
            {!overview ? (
                <p className="m-auto text-2xl text-muted-foreground">{t('oeeKiosk.loading')}</p>
            ) : (
                <>
                    <div className="grid min-h-0 flex-1 rounded-md border bg-card lg:grid-cols-2 max-lg:divide-y lg:divide-x">
                        {rollup && <Reading name={overview.mode === 'profiles' ? t('oeeKiosk.overall') : t('oeeKiosk.plant')} snapshot={rollup} />}
                        {current ? (
                            <Reading key={current.profile_id} name={current.name} place={current.area_name} snapshot={current.snapshot} />
                        ) : (
                            <p className="m-auto p-8 text-2xl text-muted-foreground">{t('oeeKiosk.no_profiles')}</p>
                        )}
                    </div>
                    {profiles.length > 1 && (
                        <ol className="mt-4 flex shrink-0 flex-wrap gap-2 lg:mt-6">
                            {profiles.map((p, i) => {
                                const on = i === profileIdx % profiles.length;
                                return (
                                    <li key={p.profile_id} aria-current={on || undefined}
                                        className={cn('flex flex-1 items-baseline justify-between gap-4 whitespace-nowrap rounded-sm border bg-card px-4 py-2 text-lg',
                                            on ? 'border-foreground' : 'text-muted-foreground')}>
                                        <span className="truncate">{p.name}</span>
                                        <span className={cn('font-semibold', !p.snapshot.unplanned && band(p.snapshot.oee).text)}>
                                            {p.snapshot.unplanned ? '–' : `${p.snapshot.oee.toFixed(0)}%`}
                                        </span>
                                    </li>
                                );
                            })}
                        </ol>
                    )}
                </>
            )}
        </WallScreen>
    );
}

/** One OEE and the three factors it is made of. */
function Reading({ name, place, snapshot }: { name: string; place?: string; snapshot: OEESnapshot }) {
    const { t } = useTranslation();
    const b = band(snapshot.oee);
    const factors = [
        { key: 'availability', value: snapshot.availability, source: snapshot.availability_source },
        { key: 'performance', value: snapshot.performance, source: snapshot.performance_source },
        { key: 'quality', value: snapshot.quality, source: snapshot.quality_source },
    ];
    return (
        <section className="flex min-h-0 min-w-0 flex-col justify-between gap-6 p-6 lg:p-10">
            <div>
                <h2 className="truncate text-3xl font-semibold lg:text-4xl">{name}</h2>
                <p className="mt-1 truncate text-xl text-muted-foreground">{place || '\u00a0'}</p>
            </div>
            <div className="flex flex-wrap items-end gap-x-8 gap-y-3">
                {/* Off shift there is no OEE: the 0 the server sends is not a reading. */}
                <p className={cn('font-semibold leading-[0.8] tracking-tight text-[clamp(6rem,15vw,15rem)]', !snapshot.unplanned && b.text)}>
                    {snapshot.unplanned ? '–' : snapshot.oee.toFixed(0)}
                    {!snapshot.unplanned && <span className="ml-2 text-[0.4em] font-normal text-muted-foreground">%</span>}
                </p>
                <StatusBadge tone={snapshot.unplanned ? 'neutral' : b.tone} className="mb-1 text-xl px-3 py-1">
                    {t(snapshot.unplanned ? 'oeeKiosk.off_shift' : `oeeKiosk.${b.key}`)}
                </StatusBadge>
            </div>
            <dl className="space-y-4 lg:space-y-5">
                {factors.map((f) => {
                    const measured = f.source !== 'none' && !snapshot.unplanned;
                    return (
                        <div key={f.key}>
                            <div className="flex items-baseline justify-between gap-4">
                                <dt className="text-xl text-muted-foreground">{t(`oee.${f.key}`)}</dt>
                                <dd className={cn('text-3xl font-semibold', measured && band(f.value).text)}>
                                    {measured ? `${f.value.toFixed(0)}%` : <span className="text-xl font-normal text-muted-foreground">{snapshot.unplanned ? '–' : t('dashboardPage.source_none')}</span>}
                                </dd>
                            </div>
                            <div className="mt-1.5 h-3 bg-muted">
                                {measured && <div className={cn('h-full', band(f.value).bar)} style={{ width: `${Math.min(100, Math.max(0, f.value))}%` }} />}
                            </div>
                        </div>
                    );
                })}
            </dl>
        </section>
    );
}
