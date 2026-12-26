import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Loader2, TrendingUp } from '@/components/icons';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented } from '@/components/ui/filters';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { BOX_LOADING } from '@/components/trend/panels/box';
import { CompareView } from '@/components/trend/panels/CompareView';
import { DistributionView } from '@/components/trend/panels/DistributionView';
import { LimitsView, type TypedLimits } from '@/components/trend/panels/LimitsView';
import { StatesView } from '@/components/trend/panels/StatesView';
import { StatsTools } from '@/components/trend/panels/StatsTools';
import { StatsView } from '@/components/trend/panels/StatsView';
import { useAnalysis } from '@/components/trend/panels/useAnalysis';
import { useStatFigures } from '@/components/trend/panels/useStatFigures';
import { MAX_ANALYSED } from '@/lib/historyAnalysis';
import { historyError } from '@/lib/historyErrors';
import { cn } from '@/lib/utils';

export type AnalysisView = 'stats' | 'distribution' | 'states' | 'limits' | 'compare';

const VIEWS: AnalysisView[] = ['stats', 'distribution', 'states', 'limits', 'compare'];

export interface AnalysisPanelProps {
    /** The pens, in the order and with the colours of the chart. */
    pens: { id: number; color: string }[];
    period: { from: number; to: number }; // epoch ms
    tz: string;
    view: AnalysisView;
    onViewChange: (v: AnalysisView) => void;
    /** Of the two tags compared, kept in the page's address. */
    xy?: [number, number];
    onXyChange?: (xy: [number, number]) => void;
    /** Shows an instant on the chart: when the maximum was. */
    onInstant?: (ms: number) => void;
}

/** What the server says about the pens over the period on screen. */
export function AnalysisPanel({ pens, period, tz, view, onViewChange, xy, onXyChange, onInstant }: AnalysisPanelProps) {
    const { t } = useTranslation();
    const [limits, setLimits] = useState<TypedLimits>({});
    const [ownXy, setOwnXy] = useState(xy);
    const { data, error, isPending, isPlaceholderData, isFetching, refetch } = useAnalysis(pens.map((p) => p.id), period, tz, limits);

    // On a phone the views do not fit: the chosen one is brought into sight.
    const views = useRef<HTMLDivElement>(null);
    useEffect(() => {
        const row = views.current?.querySelector('[role=radiogroup]'), on = row?.querySelector<HTMLElement>('[aria-checked=true]');
        if (row && on) row.scrollLeft = Math.max(0, on.offsetLeft - (row.clientWidth - on.offsetWidth) / 2);
    }, [view]);

    const color = (id: number) => pens.find((p) => p.id === id)?.color;
    // In the order of the chart, and without the pens taken away since the last answer.
    const report = data && { ...data, tags: pens.flatMap((p) => data.tags.find((a) => a.id === p.id) ?? []) };
    const figures = useStatFigures(report?.tags ?? []);

    if (pens.length === 0) {
        return <EmptyState icon={TrendingUp} title={t('historyTools.analysis.no_tags')} description={t('historyTools.analysis.no_tags_help')} />;
    }
    const shared = report && { report, color, tz: report.tz, onInstant };
    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
            <div ref={views} className="flex min-w-0 flex-wrap items-center gap-2">
                <Segmented label={t('historyTools.analysis.view')} value={view} onValueChange={onViewChange} className="[&>button]:flex-none"
                    options={VIEWS.map((v) => ({ value: v, label: t(`historyTools.analysis.views.${v}`) }))} />
                {isFetching && data && <Loader2 size={16} className="shrink-0 animate-spin text-muted-foreground" aria-label={t('common.loading')} />}
                {report && !error && view === 'stats' && <div className="ml-auto flex items-center gap-2"><StatsTools report={report} tz={report.tz} figures={figures} /></div>}
            </div>
            {pens.length > MAX_ANALYSED && <p className="text-sm text-status-warning">{t('historyTools.analysis.first_only', { n: MAX_ANALYSED })}</p>}
            {!!error && <ErrorState title={t('historyTools.analysis.failed')} error={historyError(error, t)} onRetry={() => void refetch()} />}
            {isPending && !error && <PageSkeleton rows={Math.min(6, pens.length)} className={BOX_LOADING} />}
            {shared && !error && (
                <div className={cn('transition-opacity', isPlaceholderData && 'opacity-60')} aria-busy={isPlaceholderData}>
                    {view === 'stats' && <StatsView {...shared} figures={figures.shown} />}
                    {view === 'distribution' && <DistributionView {...shared} />}
                    {view === 'states' && <StatesView {...shared} />}
                    {view === 'limits' && <LimitsView {...shared} limits={limits} onLimitsChange={setLimits} />}
                    {view === 'compare' && <CompareView {...shared} xy={xy ?? ownXy} onXyChange={(v) => { setOwnXy(v); onXyChange?.(v); }} />}
                </div>
            )}
        </div>
    );
}
