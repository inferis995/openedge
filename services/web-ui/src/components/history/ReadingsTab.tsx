import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router-dom';
import { Table2 } from '@/components/icons';
import { ExportDialog } from '@/components/trend/ExportDialog';
import { StatsView } from '@/components/trend/panels/StatsView';
import { useAnalysis } from '@/components/trend/panels/useAnalysis';
import { ReadingsTable } from '@/components/trend/ReadingsTable';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { useCanExport } from '@/hooks/useCanExport';
import { historyError } from '@/lib/historyErrors';
import { MAX_SHOWN, trendAddress } from '@/lib/historyView';
import type { TrendPeriod } from '@/lib/trendPeriod';
import { cn } from '@/lib/utils';
import { TagChips } from './TagChips';
import { TagsDialog } from './TagsDialog';
import { useTagList, type ListedTag } from './useTagList';

interface Props {
    ids: number[];
    onIds: (ids: number[]) => void;
    period: TrendPeriod;
    /** The same, in instants. */
    span: { from: number; to: number };
    tz: string;
}

/** The readings of some tags as numbers: in brief, one by one, and as a file. */
export function ReadingsTab(props: Props) {
    const { t } = useTranslation();
    const { ids, onIds } = props;
    const { tags, error, refetch } = useTagList();
    const [choosing, setChoosing] = useState(false);

    const chosen = ids.flatMap((id) => tags?.find((x) => x.id === id) ?? []);
    let body;
    if (ids.length > 0 && !tags) {
        body = error ? <ErrorState title={t('historyTools.choose.failed')} error={error} onRetry={() => void refetch()} /> : <PageSkeleton rows={8} />;
    } else if (chosen.length === 0) {
        body = (
            <div className="rounded-lg border bg-card">
                <EmptyState icon={Table2} title={t(ids.length ? 'historyPage.tags_gone' : 'historyPage.start')} description={t('historyPage.start_help')}
                    action={<Button onClick={() => setChoosing(true)}>{t('historyTools.choose.open')}</Button>} />
            </div>
        );
    } else body = <Chosen {...props} tags={chosen} onChange={() => setChoosing(true)} />;
    return (
        <>
            {body}
            <TagsDialog open={choosing} onOpenChange={setChoosing} chosen={chosen.map((x) => x.id)} onChoose={onIds} max={MAX_SHOWN} />
        </>
    );
}

/** How much of the trend is around an instant one asks to see there. */
const AROUND = 30 * 60e3;

function Chosen({ tags, onIds, onChange, period, span, tz }: Props & { tags: ListedTag[]; onChange: () => void }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const mayExport = useCanExport();
    const [exporting, setExporting] = useState(false);
    const ids = tags.map((x) => x.id);
    const onInstant = (ms: number) => void navigate(trendAddress(ids, { from: ms - AROUND, to: Math.min(Date.now(), ms + AROUND) }));

    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0 flex-1 basis-80">
                    <TagChips tags={tags} removeLabel={(name) => t('historyTools.choose.remove', { name })} onRemove={(id) => onIds(ids.filter((x) => x !== id))}>
                        <Button variant="ghost" size="sm" onClick={onChange}>{t('historyTools.choose.change')}</Button>
                    </TagChips>
                </div>
                <div className="flex flex-wrap gap-2">
                    <Button asChild variant="outline"><Link to={trendAddress(ids, period)}>{t('historyPage.to_trend')}</Link></Button>
                    {mayExport && <Button onClick={() => setExporting(true)}>{t('historyPage.export')}</Button>}
                </div>
            </div>

            <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-labelledby="history-brief">
                <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                    <h2 id="history-brief" className="text-base font-semibold">{t('historyPage.brief')}</h2>
                    <Link to={trendAddress(ids, period, 'stats')} className="text-sm text-primary hover:underline max-sm:py-2">{t('historyPage.all_statistics')}</Link>
                </div>
                <Brief ids={ids} span={span} tz={tz} onInstant={onInstant} />
            </section>

            <section className="grid grid-cols-[minmax(0,1fr)] gap-3" aria-labelledby="history-readings">
                <h2 id="history-readings" className="text-base font-semibold">{t('historyPage.detail')}</h2>
                <ReadingsTable pens={tags.map((x) => ({ id: x.id, name: x.name, color: '' }))} period={span} tz={tz} onInstant={onInstant} />
            </section>

            {exporting && <ExportDialog open onOpenChange={setExporting} tags={tags} period={{ start: span.from, end: span.to }} tz={tz} />}
        </div>
    );
}

function Brief({ ids, span, tz, onInstant }: { ids: number[]; span: Props['span']; tz: string; onInstant: (ms: number) => void }) {
    const { t } = useTranslation();
    const { data, error, isPlaceholderData, refetch } = useAnalysis(ids, span, tz, {});
    if (error) return <ErrorState title={t('historyTools.analysis.failed')} error={historyError(error, t)} onRetry={() => void refetch()} className="py-6" />;
    if (!data) return <PageSkeleton rows={Math.min(12, Math.ceil(ids.length * 1.5))} />;
    const report = { ...data, tags: ids.flatMap((id) => data.tags.find((a) => a.id === id) ?? []) };
    return (
        <div className={cn('transition-opacity', isPlaceholderData && 'opacity-60')} aria-busy={isPlaceholderData}>
            <StatsView report={report} color={() => undefined} tz={data.tz} onInstant={onInstant} />
        </div>
    );
}
