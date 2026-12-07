import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, ChevronRight } from 'lucide-react';
import type { AlarmEvent } from '@/api/alarms';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { AlarmStatusBadge, SeverityBadge } from '@/components/alarms/SeverityBadge';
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
                        <Link to={`/alarms/${e.id}`} className="flex min-h-16 min-w-0 flex-1 items-center gap-3 px-3 py-2 hover:bg-muted/40">
                            <span className="flex min-w-0 flex-1 flex-col gap-1">
                                <span className="flex items-center gap-2">
                                    <SeverityBadge severity={e.severity} />
                                    <AlarmStatusBadge status={e.status} />
                                </span>
                                <span className="truncate font-medium">{name}</span>
                                <span className="truncate text-xs text-muted-foreground">
                                    {e.message}
                                    {e.value_at_trigger != null && ` · ${formatLiveValue(e.value_at_trigger, 2)}`}
                                    {' · '}{timeAgo(Date.parse(e.trigger_time), i18n.language)}
                                </span>
                            </span>
                            <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden />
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
