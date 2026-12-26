import { useMemo, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { addDays, addHours, format, isSameDay, parse, setHours, startOfDay, startOfHour } from 'date-fns';
import { useTranslation } from 'react-i18next';
import { CalendarCheck, ChevronLeft, ChevronRight, Plus } from '@/components/icons';

import { resourcesApi, type Booking } from '@/api/resources';
import { NativeSelect } from '@/components/ui/native-select';
import { BookingDialog } from '@/components/resources/BookingDialog';
import { BookingBadge } from '@/components/resources/common';
import { ConnectorsSection } from '@/components/resources/ConnectorsSection';
import { useReread, useResources } from '@/components/resources/useResources';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { useNow } from '@/hooks/useNow';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { bookingLabel, byDay, distinct, sourceName, spanText, viewPeriod, type BookingView } from '@/lib/resources';
import { cn } from '@/lib/utils';
import { periodText } from '@/lib/verticals';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The bookings of a day or a week (docs/modules/RESOURCES.md): any member
// writes them; for the administrators, the systems they come from.

/** At most as many as the server answers. */
const MAX = 5000;
const DATE = 'yyyy-MM-dd';

export default function ResourceBookingsPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const reread = useReread();
    const now = useNow();
    const [view, setView] = useState<BookingView>('day');
    // null: today, whatever day it becomes while the page stays open.
    const [picked, setPicked] = useState<Date | null>(null);
    const day = picked ?? startOfDay(now);
    const setDay = (d: Date) => setPicked(isSameDay(d, now) ? null : d);
    const [resource, setResource] = useState('');
    const [customer, setCustomer] = useState('');
    const [editing, setEditing] = useState<Booking | 'new' | null>(null);
    const { data: resources } = useResources();
    const period = viewPeriod(view, day);
    const range = { from: period.from.toISOString(), to: period.to.toISOString() };
    const list = useQuery({
        queryKey: ['resources', selectedOrgId, 'bookings', range.from, range.to],
        queryFn: () => resourcesApi.bookings(range),
        enabled: !!selectedOrgId,
        refetchInterval: 30_000,
    });
    const all = useMemo(() => list.data ?? [], [list.data]);
    // What is chosen stays among the choices, also on a day without it.
    const codes = useMemo(() => distinct([...(resources ?? []).map((r) => r.code), ...all.map((b) => b.resource), resource]), [resources, all, resource]);
    const customers = useMemo(() => distinct([...all.map((b) => b.customer), customer]), [all, customer]);
    const change = useMutation({
        mutationFn: ({ b, cancelled }: { b: Booking; cancelled: boolean }) => resourcesApi.saveBooking({ cancelled }, b.id),
        onSuccess: (_, { cancelled }) => { reread(); showApiSuccess(t(cancelled ? 'res.bk.cancelled_ok' : 'res.bk.restored')); },
        onError: (e) => showApiError(e),
    });
    const remove = useMutation({
        mutationFn: (id: number) => resourcesApi.removeBooking(id),
        onSuccess: () => { reread(); showApiSuccess(t('res.deleted')); },
        onError: (e) => showApiError(e),
    });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;

    const lang = i18n.language;
    const step = view === 'week' ? 7 : 1;
    const shown = all.filter((b) => (!resource || b.resource === resource) && (!customer || b.customer === customer));
    const unknown = (b: Booking) => !!b.resource && !!resources && !resources.some((r) => r.code === b.resource);
    const askCancel = async (b: Booking) => {
        const from = sourceName(b, t('res.bk.api_name'));
        if (await confirmAction({
            title: t('res.bk.cancel_title', { what: bookingLabel(b) }), description: [t('res.bk.cancel_help'), from && t('res.bk.cancel_imported', { name: from })].filter(Boolean).join(' '),
            confirmLabel: t('res.bk.cancel_ok'), cancelLabel: t('res.bk.cancel_no'),
        })) change.mutate({ b, cancelled: true });
    };
    const askRemove = async (b: Booking) => {
        if (await confirmAction({ title: t('res.bk.delete_title', { what: bookingLabel(b) }), description: t('res.bk.delete_help'), destructive: true })) remove.mutate(b.id);
    };
    // A new one starts at the next hour of today, at 9 of another day.
    const start = isSameDay(day, now) ? addHours(startOfHour(now), 1) : setHours(day, 9);
    const add = <Button size="sm" onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden /> {t('res.bk.new')}</Button>;
    return (
        <div className="space-y-4">
            <PageHeader title={t('res.bk.title')} icon={CalendarCheck} description={t('res.bk.help')} actions={add} />
            <div className="flex flex-wrap items-center gap-2">
                <div className="flex items-center gap-1">
                    <Button size="icon" variant="outline" className="size-9" aria-label={t('res.bk.prev')} onClick={() => setDay(addDays(day, -step))}><ChevronLeft className="size-4" aria-hidden /></Button>
                    <Button size="sm" variant="outline" onClick={() => setPicked(null)}>{t('res.bk.today')}</Button>
                    <Button size="icon" variant="outline" className="size-9" aria-label={t('res.bk.next')} onClick={() => setDay(addDays(day, step))}><ChevronRight className="size-4" aria-hidden /></Button>
                </div>
                <Input type="date" className="h-9 w-40" aria-label={t('res.bk.pick_day')} value={format(day, DATE)}
                    onChange={(e) => { if (e.target.value) setDay(parse(e.target.value, DATE, new Date())); }} />
                <div role="group" aria-label={t('res.bk.view')} className="flex items-center gap-1">
                    {(['day', 'week'] as const).map((v) => (
                        <Button key={v} size="sm" variant={view === v ? 'secondary' : 'ghost'} aria-pressed={view === v} onClick={() => setView(v)}>{t(`res.bk.${v}`)}</Button>
                    ))}
                </div>
                <div className="flex w-full flex-wrap gap-2 sm:ml-auto sm:w-auto">
                    <NativeSelect className="h-9 min-w-0 flex-1 py-1 sm:w-44 sm:flex-none" aria-label={t('res.bk.resource')} value={resource} onChange={(e) => setResource(e.target.value)}>
                        <option value="">{t('res.bk.all_resources')}</option>
                        {codes.map((c) => <option key={c} value={c}>{c}</option>)}
                    </NativeSelect>
                    <NativeSelect className="h-9 min-w-0 flex-1 py-1 sm:w-44 sm:flex-none" aria-label={t('res.bk.customer')} value={customer} onChange={(e) => setCustomer(e.target.value)}>
                        <option value="">{t('res.bk.all_customers')}</option>
                        {customers.map((c) => <option key={c} value={c}>{c}</option>)}
                    </NativeSelect>
                </div>
            </div>
            <div className="flex flex-wrap items-baseline gap-x-3" aria-live="polite">
                <h2 className="text-base font-semibold first-letter:uppercase">
                    {view === 'day' ? day.toLocaleDateString(lang, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' })
                        : periodText({ from: format(period.from, DATE), to: format(period.to, DATE) }, lang)}
                </h2>
                {list.data && <span className="text-sm text-muted-foreground">{t('res.bk.count', { count: shown.length })}</span>}
            </div>
            {all.length >= MAX && <p role="status" className="text-sm text-status-warning">{t('res.bk.limit', { max: MAX })}</p>}
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} errorTitle={t('res.bk.load_failed')}>
                {all.length === 0 ? <EmptyState icon={CalendarCheck} title={t('res.bk.none')} description={t('res.bk.none_help')} action={add} />
                    : shown.length === 0 && <p className="py-6 text-center text-sm text-muted-foreground">{t('res.bk.none_filter')}</p>}
                <div className="space-y-4">
                    {byDay(shown, period.from).map((g) => (
                        <section key={g.day.getTime()} className="space-y-2">
                            {view === 'week' && <h3 className="text-sm font-medium first-letter:uppercase">{g.day.toLocaleDateString(lang, { weekday: 'long', day: 'numeric', month: 'long' })}</h3>}
                            <ul className="divide-y rounded-md border bg-card">
                                {g.bookings.map((b) => {
                                    const from = sourceName(b, t('res.bk.api_name'));
                                    const details = [b.customer, b.people !== undefined && t('res.bk.people_n', { count: b.people })].filter(Boolean).join(', ');
                                    return (
                                        <li key={b.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 p-3 md:grid-cols-[11rem_9rem_minmax(0,1fr)_11rem_auto]">
                                            <span className="text-sm tabular-nums">{spanText(b.from, b.to, lang, g.day)}</span>
                                            <span className="col-start-1 min-w-0 break-words text-sm font-medium md:col-start-auto">
                                                {b.resource}{' '}
                                                {unknown(b) && <StatusBadge tone="warning" dot={false} className="whitespace-normal">{t('res.bk.unknown_mark')}</StatusBadge>}
                                            </span>
                                            <div className="col-start-1 min-w-0 md:col-start-auto">
                                                <p className={cn('break-words text-sm', b.cancelled && 'text-muted-foreground line-through')}>{bookingLabel(b)}</p>
                                                {details && <p className="break-words text-xs text-muted-foreground">{details}</p>}
                                                {from && <p className="break-words text-xs text-muted-foreground">{t('res.bk.from_source', { name: from })}</p>}
                                            </div>
                                            <span className="col-start-1 flex md:col-start-auto"><BookingBadge b={b} now={now} /></span>
                                            <div className="col-start-2 row-start-1 row-end-5 flex items-center self-start md:col-start-auto md:row-auto md:self-center">
                                                <RowActions label={bookingLabel(b)} actions={[
                                                    { id: 'edit', label: t('common.edit'), onSelect: () => setEditing(b), primary: true },
                                                    b.cancelled ? { id: 'restore', label: t('res.bk.restore'), onSelect: () => change.mutate({ b, cancelled: false }) }
                                                        : { id: 'cancel', label: t('res.bk.cancel'), onSelect: () => void askCancel(b) },
                                                    ...(isAdmin ? [{ id: 'delete', label: t('common.delete'), onSelect: () => void askRemove(b), destructive: true, separatorBefore: true }] : []),
                                                ]} />
                                            </div>
                                        </li>
                                    );
                                })}
                            </ul>
                        </section>
                    ))}
                </div>
            </QueryState>
            {isAdmin && <ConnectorsSection />}
            {editing && (
                <BookingDialog booking={editing === 'new' ? undefined : editing} customers={customers} onClose={() => setEditing(null)}
                    initial={{ resource, customer, start: start.toISOString(), end: addHours(start, 1).toISOString() }} />
            )}
        </div>
    );
}
