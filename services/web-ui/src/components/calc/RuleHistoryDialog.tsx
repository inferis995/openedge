import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { rulesApi, type Rule, type RuleStateName } from '@/api/calc';
import type { StatusTone } from '@/lib/status';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { StatusBadge } from '@/components/ui/status-badge';
import { ExpressionView } from './ExpressionView';
import { formatMoment, formatPeriod } from './format';
import { outcomeText, ruleTone } from './ruleText';

const TONE: Record<Exclude<RuleStateName, 'active'>, StatusTone> = { inactive: 'neutral', pending: 'neutral', cleared: 'good' };

/** A rule read in full, and every time it changed state with what its actions did. */
export function RuleHistoryDialog({ rule, tagName, onClose }: { rule: Rule; tagName: (id: number) => string; onClose: () => void }) {
    const { t } = useTranslation();
    const { data: events, error, refetch } = useQuery({
        queryKey: ['rule-events', rule.id],
        queryFn: () => rulesApi.events(rule.id),
        refetchInterval: 5000,
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('rulesPage.events_of', { name: rule.name })}</DialogTitle>
                    <DialogDescription>{t('rulesPage.events_desc')}</DialogDescription>
                </DialogHeader>
                <ExpressionView expression={rule.condition} inputs={rule.inputs} className="block rounded-md bg-muted px-3 py-2" />
                <DetailList columns={2}>
                    <DetailItem label={t('rulesPage.for_label')}>{rule.for_ms > 0 && formatPeriod(rule.for_ms)}</DetailItem>
                    <DetailItem label={t('rulesPage.last_fired')}>{rule.state.last_fired_at && formatMoment(rule.state.last_fired_at)}</DetailItem>
                    <DetailItem label={t('rulesPage.clears_when')}>
                        {rule.clear_condition && <ExpressionView expression={rule.clear_condition} inputs={rule.inputs} />}
                    </DetailItem>
                    <DetailItem label={t('calcPage.last_eval')}>{rule.state.last_eval_at && formatMoment(rule.state.last_eval_at)}</DetailItem>
                </DetailList>
                {error ? <ErrorState title={t('rulesPage.events_failed')} error={error} onRetry={() => void refetch()} /> : !events ? (
                    <div className="space-y-2" aria-busy="true"><Skeleton className="h-8 w-full" /><Skeleton className="h-8 w-full" /><Skeleton className="h-8 w-2/3" /></div>
                ) : events.length === 0 ? <p className="text-sm text-muted-foreground">{t('rulesPage.no_events')}</p> : (
                    <ul className="divide-y border-t text-sm">
                        {events.map((e) => (
                            <li key={e.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-4 gap-y-1 py-2 sm:grid-cols-[7.5rem_minmax(0,1fr)_minmax(0,1.4fr)]">
                                <span>
                                    <StatusBadge tone={e.to === 'active' ? ruleTone(rule) : TONE[e.to]}>{t(`rulesPage.state_${e.to}`)}</StatusBadge>
                                </span>
                                <span className="text-muted-foreground max-sm:text-right">{formatMoment(e.at)}</span>
                                <span className="max-sm:col-span-2">
                                    {(e.outcome ?? []).map((o, i) => (
                                        <span key={i} className={o.ok ? 'block' : 'block text-status-critical'}>{outcomeText(o, tagName)}</span>
                                    ))}
                                    {!e.handled_at && e.to !== 'pending' && e.to !== 'inactive' && (
                                        <span className="text-muted-foreground">{t('rulesPage.waiting_outcome')}</span>
                                    )}
                                </span>
                            </li>
                        ))}
                    </ul>
                )}
            </DialogContent>
        </Dialog>
    );
}
