import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { organizationsApi } from '@/api/organizations';
import { Button } from '@/components/ui/button';
import { Segmented } from '@/components/ui/filters';
import { useChartTheme } from '@/hooks/useChartTheme';
import { useTrendData } from '@/hooks/useTrendData';
import { namedPens } from '@/hooks/useTrendTags';
import { isState } from '@/lib/trendData';
import { formatWindow } from '@/lib/trendFormat';
import type { TrendPeriod } from '@/lib/trendPeriod';
import { around, newPen, trendUrl } from '@/lib/trendView';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { ChartNotices } from './ChartNotices';
import type { ChartSpec } from './chart/scene';
import { TrendChart } from './chart/TrendChart';
import { LiveFeed } from './LiveFeed';
import { useChartBox } from './useChartBox';
import { useForecasts } from './useForecasts';

const PERIODS = ['1h', '8h', '24h', '7d'] as const;
const NO_TAGS = new Map();

/** A state is a band, not a curve: it needs no more than this, with its time axis. */
const BAND_HEIGHT = 130;

/** The last hours of one tag, followed live: the trend's chart, small, with the way to the trend. */
export function HistoryChart({ tagId, name, period: given, height = 220, forecast = false, className }: {
    tagId: number;
    name: string;
    /** Chosen by who shows it: then there are no buttons for it here. */
    period?: TrendPeriod;
    height?: number;
    forecast?: boolean;
    className?: string;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const orgId = useNavigationStore(s => s.selectedOrgId);
    const orgs = useQuery({ queryKey: ['organizations'], queryFn: organizationsApi.getAll, staleTime: 5 * 60_000 });
    const zone = orgs.data?.find(o => o.id === orgId)?.timezone;
    const theme = useChartTheme();
    const { ref, points } = useChartBox();
    const [preset, setPreset] = useState<(typeof PERIODS)[number]>('24h');
    const [found, setFound] = useState<TrendPeriod | null>(null);
    const period = useMemo<TrendPeriod>(() => found ?? given ?? { preset }, [found, given, preset]);
    const live = 'preset' in period;
    const pens = useMemo(() => [{ id: tagId }], [tagId]);
    const ids = useMemo(() => [tagId], [tagId]);
    const [ahead, setAhead] = useState(0);
    const data = useTrendData({ orgId, pens, period, live, points, tz: zone, ahead });
    const { stage, answer } = data;
    const tag = data.tags.get(tagId);
    const { end } = useForecasts(stage, orgId ?? 0, ids, forecast && !!tag && !isState(tag), answer);
    const further = live && answer && end > answer.now ? Math.round(Math.min(end - answer.now, (answer.end - answer.start) / 2) / 60_000) * 60_000 : 0;
    if (further !== ahead) setAhead(further);
    const tz = data.tz ?? zone ?? 'UTC';
    const spec = useMemo<ChartSpec>(() => ({
        pens: namedPens([newPen(tagId, 0)], data.tags, NO_TAGS), layout: 'unit', scales: {}, highlighted: null, tz, lang, theme, plain: true,
        words: { yes: t('trendPage.state_yes'), no: t('trendPage.state_no'), none: t('trendPage.no_data'), doubtful: t('trendPage.doubtful'), hatched: t('trendPage.hatched') },
    }), [tagId, data.tags, tz, lang, theme, t]);
    const banded = !!answer?.series.some(isState);
    const go = (at: number) => setFound(around(at, at));
    const shown = answer ? formatWindow(answer.start, answer.end, tz, lang) : '';
    return (
        <div className={cn('grid min-w-0 gap-2', className)}>
            {live && orgId && <LiveFeed orgId={orgId} ids={ids} feed={data.feed} />}
            <div className="flex flex-wrap items-center justify-between gap-2">
                {!given && (
                    <Segmented label={t('trendPage.period')} value={found ? '' : preset} onValueChange={v => { setFound(null); if (v) setPreset(v); }}
                        options={PERIODS.map(value => ({ value, label: t(`trendPage.short_${value}`) }))} />
                )}
                <Button variant="outline" size="sm" className="ml-auto" asChild>
                    <Link to={trendUrl({ pens: [tagId], period, forecast })}>{t('trendPage.open_in_trend')}</Link>
                </Button>
            </div>
            <div ref={ref} style={{ height: banded ? Math.min(height, BAND_HEIGHT) : height }} className="flex flex-col">
                <TrendChart className="flex-1" stage={stage} spec={spec} label={t('trendPage.chart_label', { period: shown, pens: name })}>
                    <ChartNotices orgId={orgId ?? 0} stage={stage} ids={ids} answer={answer} error={data.error} loading={data.loading} settled={data.settled} fetching={data.fetching}
                        offline={live && !data.connected} tz={tz} onRetry={data.refetch} onGo={go} />
                </TrendChart>
            </div>
            {tag?.historize === false && <p className="text-xs text-muted-foreground">{t('trendPage.not_stored_one')}</p>}
        </div>
    );
}
