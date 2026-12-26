// Creates or changes a booking. The server never refuses an overlap, it
// tells it: the dialog stays to say which bookings share the time.
import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { resourcesApi, type Booking, type SavedBooking } from '@/api/resources';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { showApiSuccess } from '@/lib/api-error-handler';
import { asCode, bookingForm, bookingInput, bookingLabel, bookingProblem, distinct, hasLiveTimes, sourceName, spanText, type BookingForm } from '@/lib/resources';
import { FormField, FormFooter, Refusal } from './common';
import { useCustomers, useReread, useResources } from './useResources';

export function BookingDialog({ booking, initial, customers, onClose }: {
    booking?: Booking;
    /** What a new one starts from: the resource looked at, the time. */
    initial?: Partial<Booking>;
    /** The customers on screen, offered with those of the last months: one name written in two ways is two customers to charge. */
    customers: string[];
    onClose: () => void;
}) {
    const { t, i18n } = useTranslation();
    const reread = useReread();
    const { data: resources } = useResources();
    const { data: used = [] } = useCustomers();
    const [current, setCurrent] = useState(booking);
    const [f, setF] = useState(() => bookingForm(booking ?? initial));
    const [saved, setSaved] = useState<SavedBooking | null>(null);
    const save = useMutation({
        mutationFn: () => resourcesApi.saveBooking(bookingInput(f, current), current?.id),
        onSuccess: (b) => {
            reread();
            if (b.overlaps.length > 0) { setSaved(b); return; }
            showApiSuccess(t('res.saved'));
            onClose();
        },
    });
    const text = (k: keyof BookingForm) => ({ id: `bk-${k}`, value: f[k], onChange: (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value }) });
    const problem = bookingProblem(f, current);
    const source = current && sourceName(current, t('res.bk.api_name'));
    const code = asCode(f.resource);
    const unknown = !!code && !!resources && !resources.some((r) => r.code === code);

    if (saved) {
        const day = new Date(saved.from);
        const again = () => { setCurrent(saved); setF(bookingForm(saved)); setSaved(null); };
        return (
            <Dialog open onOpenChange={(o) => !o && onClose()}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('res.bk.overlap_title')}</DialogTitle>
                        <DialogDescription>{t('res.bk.overlap_help', { code: saved.resource })}</DialogDescription>
                    </DialogHeader>
                    <ul className="max-h-72 divide-y overflow-y-auto rounded-md border text-sm">
                        {saved.overlaps.map((b) => (
                            <li key={b.id} className="flex flex-wrap gap-x-3 px-3 py-2">
                                <span className="tabular-nums">{spanText(b.from, b.to, i18n.language, day)}</span>
                                <span className="min-w-0 flex-1 break-words">{bookingLabel(b)}{b.customer && <span className="text-muted-foreground"> ({b.customer})</span>}</span>
                            </li>
                        ))}
                    </ul>
                    <DialogFooter>
                        <Button variant="outline" onClick={again}>{t('res.bk.overlap_edit')}</Button>
                        <Button onClick={onClose}>{t('res.bk.overlap_ok')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        );
    }
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t(current ? 'res.bk.edit' : 'res.bk.new')}</DialogTitle>
                    <DialogDescription>{t('res.bk.zone', { zone: Intl.DateTimeFormat().resolvedOptions().timeZone })}</DialogDescription>
                </DialogHeader>
                <form id="booking" className="grid gap-3 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                    {source && <p className="text-sm text-muted-foreground sm:col-span-2">{t('res.bk.imported', { name: source })}</p>}
                    <FormField id="bk-resource" label={t('res.bk.resource')} className="sm:col-span-2" hint={unknown && t('res.bk.unknown', { code })}>
                        <Input {...text('resource')} list="bk-resources" maxLength={64} autoComplete="off" />
                        <datalist id="bk-resources">{(resources ?? []).map((r) => <option key={r.id} value={r.code}>{r.name}</option>)}</datalist>
                    </FormField>
                    <FormField id="bk-start" label={t('res.bk.start')}><Input {...text('start')} type="datetime-local" /></FormField>
                    <FormField id="bk-end" label={t('res.bk.end')}><Input {...text('end')} type="datetime-local" /></FormField>
                    {current && hasLiveTimes(current) && <p className="text-xs text-muted-foreground sm:col-span-2">{t('res.bk.live')}</p>}
                    <FormField id="bk-title" label={t('res.bk.what')} className="sm:col-span-2"><Input {...text('title')} maxLength={200} /></FormField>
                    <FormField id="bk-customer" label={t('res.bk.customer')}>
                        <Input {...text('customer')} list="bk-customers" maxLength={120} autoComplete="off" />
                        <datalist id="bk-customers">{distinct([...used, ...customers]).map((c) => <option key={c} value={c} />)}</datalist>
                    </FormField>
                    <FormField id="bk-people" label={t('res.bk.people')}><Input {...text('people')} type="number" min={0} step={1} /></FormField>
                    <div className="sm:col-span-2 empty:hidden"><Refusal error={save.error} /></div>
                </form>
                <FormFooter form="booking" problem={problem && t(`res.bk.problem.${problem}`)} pending={save.isPending} onClose={onClose} />
            </DialogContent>
        </Dialog>
    );
}
