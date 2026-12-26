import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CheckCircle2 } from '@/components/icons';
import type { AlarmEvent } from '@/api/alarms';
import {
    ALARM_STATES, HIDDEN_STATES, alarmWorkflowApi, stateRank, type AlarmState,
} from '@/api/alarmWorkflow';
import { Button } from '@/components/ui/button';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { AlarmStateBadge, AlarmStatusBadge } from '@/components/alarms/SeverityBadge';
import { PriorityMark, type PriorityLevel } from '@/components/ui/priority-mark';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';
import { formatLiveValue } from '@/lib/format';
import { timeAgo } from '@/lib/relativeTime';
import type { Tag } from '@/types';

function LoadingCards() {
    return (
        <ul className="space-y-2 p-3">
            {Array.from({ length: 4 }).map((_, i) => <li key={i}><Skeleton className="h-20 w-full" /></li>)}
        </ul>
    );
}

/** One alarm on a phone: a tap opens it, the button acknowledges it at once. */
function AlarmCard({ id, name, message, value, level, priorityLabel, active, over, badge, since, onAck }: {
    id: number;
    name: string;
    message: string;
    value?: number | null;
    level: PriorityLevel;
    priorityLabel: string;
    /** The condition is still there: the priority mark keeps its colour. */
    active: boolean;
    /** Nothing left to do: the title goes quiet. */
    over: boolean;
    badge: React.ReactNode;
    since: string;
    onAck?: () => void;
}) {
    const { t, i18n } = useTranslation();
    return (
        <li className="flex items-stretch">
            <Link to={`/alarms/${id}`} className="flex min-h-16 min-w-0 flex-1 items-start gap-3 px-3 py-3 hover:bg-accent/60">
                <PriorityMark level={level} active={active} label={priorityLabel} className="mt-px size-[1.375rem]" />
                <span className="flex min-w-0 flex-1 flex-col">
                    <span className={cn('line-clamp-3', over ? 'text-muted-foreground' : 'font-medium')}>{message || name}</span>
                    <span className="truncate text-xs text-muted-foreground">
                        {message ? name : ''}{value != null && ` (${formatLiveValue(value, 2)})`}
                    </span>
                    <span className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                        {badge}{timeAgo(Date.parse(since), i18n.language)}
                    </span>
                </span>
            </Link>
            {onAck && (
                <div className="flex items-center pr-3">
                    <Button variant="outline" className="min-h-11" onClick={onAck} aria-label={t('mobile.alarm.ack_named', { name })}>
                        <CheckCircle2 className="size-4" aria-hidden /> {t('alarmsPage.ack')}
                    </Button>
                </div>
            )}
        </li>
    );
}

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
    const { t } = useTranslation();
    if (loading) return <LoadingCards />;
    if (events.length === 0) return <div className="py-10">{empty}</div>;
    return (
        <ul className="divide-y">
            {events.map((e) => {
                const tag = tagsMap[e.tag_id];
                const cleared = e.status === 'CLEARED';
                return (
                    <AlarmCard key={e.id} id={e.id} message={e.message} value={e.value_at_trigger} since={e.trigger_time}
                        name={e.tag_name || (tag ? (tag.alias || tag.code) : `ID: ${e.tag_id}`)}
                        level={severityPriority(e.severity)} active={!cleared} over={cleared}
                        priorityLabel={t(`alarmsPage.severity_${(e.severity || '').toLowerCase()}`, { defaultValue: e.severity })}
                        badge={<AlarmStatusBadge status={e.status} />}
                        onAck={onAck && e.status === 'ACTIVE' ? () => onAck(e.id) : undefined} />
                );
            })}
        </ul>
    );
}

/**
 * The console on a phone: the same alarms, states and order as AlarmConsole,
 * so an alarm back to normal that nobody acknowledged is there too.
 */
export function MobileConsoleList({ orgId, empty, onAck }: { orgId: number; empty: React.ReactNode; onAck: (id: number) => void }) {
    const { t } = useTranslation();
    const [states, setStates] = useState<AlarmState[]>([]);
    const [query, setQuery] = useState('');
    const { data: rows = [], isLoading, error, refetch } = useQuery({
        queryKey: ['alarm-console', orgId],
        queryFn: () => alarmWorkflowApi.console({ include_hidden: true }),
        refetchInterval: 30_000,
    });
    const visible = useMemo(() => {
        const q = query.trim().toLowerCase();
        return rows
            .filter((r) => (states.length > 0 ? states.includes(r.state) : !HIDDEN_STATES.includes(r.state)))
            .filter((r) => !q || `${r.tag} ${r.message} ${r.machine ?? ''}`.toLowerCase().includes(q))
            .sort((a, b) => stateRank(a.state) - stateRank(b.state) || a.priority - b.priority
                || Date.parse(b.raised_at) - Date.parse(a.raised_at));
    }, [rows, states, query]);

    if (isLoading) return <LoadingCards />;
    // Not read is not "no alarms".
    if (error && rows.length === 0) return <div className="p-3"><ErrorState title={t('alarmsPage.load_failed')} error={error} onRetry={() => void refetch()} /></div>;
    if (rows.length === 0) return <div className="py-10">{empty}</div>;
    const count = (s: AlarmState) => rows.filter((r) => r.state === s).length;
    return (
        <>
            <Toolbar className="border-b p-3">
                <SearchInput value={query} onValueChange={setQuery} placeholder={t('alarmwf.search')} />
                {ALARM_STATES.filter((s) => states.includes(s) || count(s) > 0).map((s) => (
                    <FilterChip key={s} pressed={states.includes(s)} count={count(s)} title={t(`alarmwf.state_help.${s}`)}
                        onPressedChange={(on) => setStates(on ? [...states, s] : states.filter((x) => x !== s))}>
                        {t(`alarmwf.state.${s}`)}
                    </FilterChip>
                ))}
            </Toolbar>
            {visible.length === 0 ? <div className="py-10">{empty}</div> : (
                <ul className="divide-y">
                    {visible.map((r) => (
                        <AlarmCard key={r.id} id={r.id} name={r.tag} message={r.message} value={r.value} since={r.raised_at}
                            level={Math.min(4, Math.max(1, r.priority)) as PriorityLevel} priorityLabel={t(`alarmwf.priority.${r.priority}`)}
                            active={r.state === 'UNACK' || r.state === 'ACKED'} over={false}
                            badge={<AlarmStateBadge state={r.state} />}
                            onAck={!r.acked_at && r.state !== 'OOSRV' ? () => onAck(r.id) : undefined} />
                    ))}
                </ul>
            )}
        </>
    );
}
