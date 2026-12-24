import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { CheckCircle2 } from '@/components/icons';
import type { AlarmEvent } from '@/api/alarms';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { AlarmStatusBadge } from '@/components/alarms/SeverityBadge';
import { PriorityMark } from '@/components/ui/priority-mark';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';
import { formatLiveValue } from '@/lib/format';
import { timeAgo } from '@/lib/relativeTime';
import type { Tag } from '@/types';

/**
 * The alarm table as a list of cards, for phones: one tap opens the alarm
 * (with the acknowledgement and its comment), the button acknowledges at
 * once. Shown under md; the table stays from md upwards.
 */
export function MobileAlarmList({ events, tagsMap, loading, empty, onAck }: {
    events: AlarmEvent[];
    tagsMap: Record<number, Tag>;
    loading: boolean;
    empty: React.ReactNode;
    onAck?: (id: number) => void;
}) {
    const { t, i18n } = useTranslation();
    const severityWord = (s: string) => t(`alarmsPage.severity_${(s || '').toLowerCase()}`, { defaultValue: s });
    if (loading) {
        return (
            <ul className="space-y-2 p-3">
                {Array.from({ length: 4 }).map((_, i) => <li key={i}><Skeleton className="h-20 w-full" /></li>)}
            </ul>
        );
    }
    if (events.length === 0) return <div className="py-10">{empty}</div>;
    return (
        <ul className="divide-y">
            {events.map((e) => {
                const tag = tagsMap[e.tag_id];
                const name = e.tag_name || (tag ? (tag.alias || tag.code) : `ID: ${e.tag_id}`);
                return (
                    <li key={e.id} className="flex items-stretch">
                        <Link to={`/alarms/${e.id}`} className="flex min-h-16 min-w-0 flex-1 items-start gap-3 px-3 py-3 hover:bg-accent/60">
                            <PriorityMark level={severityPriority(e.severity)} active={e.status !== 'CLEARED'} label={severityWord(e.severity)} className="mt-px size-[1.375rem]" />
                            <span className="flex min-w-0 flex-1 flex-col">
                                <span className={cn('line-clamp-2', e.status === 'CLEARED' ? 'text-muted-foreground' : 'font-medium')}>{e.message || name}</span>
                                <span className="truncate text-xs text-muted-foreground">
                                    {e.message ? name : ''}{e.value_at_trigger != null && ` (${formatLiveValue(e.value_at_trigger, 2)})`}
                                </span>
                                <span className="mt-1 flex items-center gap-2 text-xs text-muted-foreground">
                                    <AlarmStatusBadge status={e.status} />{timeAgo(Date.parse(e.trigger_time), i18n.language)}
                                </span>
                            </span>
                        </Link>
                        {onAck && e.status === 'ACTIVE' && (
                            <div className="flex items-center pr-3">
                                <Button variant="outline" className="min-h-11 gap-1.5" onClick={() => onAck(e.id)}
                                    aria-label={t('mobile.alarm.ack_named', { name })}>
                                    <CheckCircle2 className="size-4" aria-hidden /> {t('alarmsPage.ack')}
                                </Button>
                            </div>
                        )}
                    </li>
                );
            })}
        </ul>
    );
}
