// A resource's plan from 6 hours ago to the next 18: its bookings, the
// windows it must run in, when it ran, the commands that failed; under it
// the same in words.
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { resourcesApi, type Resource, type ResourceAction } from '@/api/resources';
import { useNote } from '@/components/automation/useNote';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { InfoTip } from '@/components/verticals/kit';
import { useNow } from '@/hooks/useNow';
import { atText, bookingLabel, lanes, manualBy, runs, segment, spanText, type Segment } from '@/lib/resources';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { BookingBadge } from './common';

const HOUR = 3600_000;
const BEFORE = 6 * HOUR;
const AFTER = 18 * HOUR;

const place = (s: Segment) => ({ left: `${s.left}%`, width: `${s.width}%` });

export function ResourcePlan({ resource }: { resource: Resource }) {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const note = useNote();
    const now = useNow(60_000);
    const from = now - BEFORE;
    const to = now + AFTER;
    // The commands of a whole day back: one sent before the timeline begins says how the resource was then.
    const plan = useQuery({
        queryKey: ['resources', selectedOrgId, 'plan', resource.id],
        queryFn: () => resourcesApi.plan(resource.id, { from: new Date(Date.now() - 24 * HOUR).toISOString(), to: new Date(Date.now() + AFTER).toISOString() }),
        refetchInterval: 30_000,
    });
    const lang = i18n.language;
    const today = new Date(now);
    const data = plan.data;
    const bookings = (data?.bookings ?? []).filter((b) => Date.parse(b.to) > from);
    const rows = lanes(bookings.filter((b) => !b.cancelled));
    const failed = (data?.actions ?? []).filter((a) => !a.ok && Date.parse(a.at) > from);
    const firstHour = new Date(from).setMinutes(0, 0, 0) + HOUR;
    const hours = Array.from({ length: 24 }, (_, i) => firstHour + i * HOUR).filter((h) => h < to && new Date(h).getHours() % 3 === 0);
    const left = (at: number) => `${(100 * (at - from)) / (to - from)}%`;
    const names = new Map((data?.bookings ?? []).map((b) => [b.id, bookingLabel(b)]));
    const reason = (a: ResourceAction) => {
        const by = manualBy(a.reason);
        if (by) return t('res.plan.by_hand', { by });
        const what = a.booking_id !== undefined && names.get(a.booking_id);
        return what ? t('res.plan.by_booking', { what }) : t('res.plan.by_plan');
    };
    const label = 'truncate text-xs leading-5 text-muted-foreground';
    return (
        <QueryState isLoading={plan.isLoading} error={plan.error} onRetry={() => void plan.refetch()} errorTitle={t('res.plan.load_failed')} skeleton="form">
            <div className="space-y-4">
                <div className="flex gap-2">
                    <div className="w-[4.75rem] shrink-0 pt-5" aria-hidden>
                        <div className={label} style={{ height: `${Math.max(1, rows.length) * 1.5}rem` }}>{t('res.plan.bookings')}</div>
                        <div className={cn(label, 'h-5')}>{t('res.plan.window')}</div>
                        <div className={cn(label, 'h-5')}>{t('res.plan.ran')}</div>
                    </div>
                    <div className="relative min-w-0 flex-1 overflow-hidden pt-5" role="img" aria-label={t('res.plan.label', { code: resource.code })}>
                        {hours.map((h) => (
                            <div key={h} className={cn('absolute inset-y-0 border-l border-border', new Date(h).getHours() % 6 !== 0 && 'max-sm:hidden')} style={{ left: left(h) }}>
                                <span className={cn('block pl-1 text-xs leading-5 text-muted-foreground', h > to - 2 * HOUR ? 'hidden' : h > to - 5 * HOUR && 'max-sm:hidden')}>
                                    {new Date(h).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' })}
                                </span>
                            </div>
                        ))}
                        {(rows.length ? rows : [[]]).map((row, i) => (
                            <div key={i} className="relative h-6">
                                {row.map((b) => {
                                    const s = segment(b.from, b.to, from, to);
                                    return s && (
                                        <div key={b.id} title={`${bookingLabel(b)}, ${spanText(b.from, b.to, lang, today)}`} style={place(s)}
                                            className="absolute inset-y-0.5 z-10 truncate rounded border border-signal-info/60 bg-card px-1 text-xs leading-[1.125rem]">
                                            <span className="max-sm:hidden">{bookingLabel(b)}</span>
                                        </div>
                                    );
                                })}
                            </div>
                        ))}
                        <div className="relative h-5">
                            {(data?.windows ?? []).map((w) => {
                                const s = segment(w.start, w.end, from, to);
                                return s && <div key={w.start} title={`${t('res.plan.window')}, ${spanText(w.start, w.end, lang, today)}`} style={place(s)} className="absolute inset-y-1.5 rounded-sm bg-signal-info/50" />;
                            })}
                        </div>
                        <div className="relative h-5">
                            {runs(data?.actions ?? [], data?.before ?? '', from, to, now).map((s) => <div key={s.left} style={place(s)} className="absolute inset-y-1.5 rounded-sm bg-signal-good" />)}
                            {failed.map((a) => (
                                <div key={a.id} title={`${t('res.plan.failed')}: ${note(a.detail)}`} style={{ left: left(Date.parse(a.at)) }} className="absolute inset-y-0.5 w-1 -translate-x-1/2 rounded-sm bg-signal-critical" />
                            ))}
                        </div>
                        <div className="absolute bottom-0 top-5 border-l-2 border-foreground" style={{ left: left(now) }} title={t('res.plan.now')} />
                    </div>
                </div>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground" aria-hidden>
                    <span className="inline-flex items-center gap-1.5"><span className="h-3 w-0.5 bg-foreground" />{t('res.plan.now')}</span>
                    {failed.length > 0 && <span className="inline-flex items-center gap-1.5"><span className="h-3 w-1 rounded-sm bg-signal-critical" />{t('res.plan.failed')}</span>}
                </div>
                <div className="grid gap-4 lg:grid-cols-2">
                    <div className="min-w-0">
                        <h3 className="flex items-center gap-1 text-sm font-semibold">{t('res.plan.bookings')}<InfoTip>{t('res.plan.help')}</InfoTip></h3>
                        {bookings.length === 0 ? <p className="text-sm text-muted-foreground">{t('res.plan.no_bookings')}</p> : (
                            <ul className="divide-y text-sm">
                                {bookings.map((b) => (
                                    <li key={b.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2">
                                        <span className="tabular-nums">{spanText(b.from, b.to, lang, today)}</span>
                                        <span className="min-w-0 flex-1 break-words max-sm:order-last max-sm:basis-full">{bookingLabel(b)}{b.customer && <span className="text-muted-foreground"> ({b.customer})</span>}</span>
                                        <span className="flex max-sm:ml-auto"><BookingBadge b={b} now={now} /></span>
                                    </li>
                                ))}
                            </ul>
                        )}
                    </div>
                    <div className="min-w-0">
                        <h3 className="flex h-6 items-center text-sm font-semibold">{t('res.plan.commands')}</h3>
                        {(data?.actions ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('res.plan.no_commands')}</p> : (
                            <ul className="max-h-72 divide-y overflow-y-auto text-sm">
                                {[...(data?.actions ?? [])].reverse().map((a) => (
                                    <li key={a.id} className="py-2">
                                        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                                            <span className="tabular-nums">{atText(a.at, lang, today)}</span>
                                            <span className="min-w-0 flex-1 break-words max-sm:order-last max-sm:basis-full">{t(`res.plan.${a.action}`)} <span className="text-muted-foreground">{reason(a)}</span></span>
                                            <StatusBadge className="max-sm:ml-auto" tone={a.ok ? 'good' : 'critical'}>{t(a.ok ? 'res.plan.sent' : 'res.plan.not_sent')}</StatusBadge>
                                        </div>
                                        {!a.ok && <p className="break-words text-xs text-status-critical">{note(a.detail)}, {t('res.attempts', { count: a.attempts })}</p>}
                                    </li>
                                ))}
                            </ul>
                        )}
                    </div>
                </div>
            </div>
        </QueryState>
    );
}
