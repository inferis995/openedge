// What each customer owes, opened on the services used and on the bookings
// they were used for; what nobody can be charged for comes last, apart.
import { Fragment, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ChevronDown } from '@/components/icons';

import type { ChargesReport, Usage } from '@/api/resources';
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { money, num } from '@/lib/buildings';
import { cn } from '@/lib/utils';

export function ChargesTable({ report }: { report: ChargesReport }) {
    const { t, i18n } = useTranslation();
    const [open, setOpen] = useState<string | null>(null);
    const lang = i18n.language;
    const cost = (v: number) => money(v, lang, report.currency);
    const figure = 'text-right tabular-nums';
    const wide = cn(figure, 'max-md:hidden');
    // The same columns for a customer, a service and a booking, so they read down.
    const figures = (u: Usage) => (
        <>
            <TableCell className={wide}>{u.sessions}</TableCell>
            <TableCell className={wide}>{num(u.hours, lang)}</TableCell>
            <TableCell className={wide}>{cost(u.energy_cost)}<div className="text-xs text-muted-foreground">{num(u.kwh, lang)} kWh</div></TableCell>
            <TableCell className={wide}>{cost(u.time_cost)}</TableCell>
            <TableCell className={cn(figure, 'font-medium')}>{cost(u.total)}</TableCell>
        </>
    );
    const narrow = (u: Usage) => <div className="text-xs text-muted-foreground md:hidden">{num(u.hours, lang)} h, {num(u.kwh, lang)} kWh</div>;
    const heading = (text: string) => <TableRow className="bg-muted/40 hover:bg-muted/40"><TableCell colSpan={6} className="py-1.5 first:pl-10 text-xs font-medium text-muted-foreground">{text}</TableCell></TableRow>;
    const detail = (key: string, name: ReactNode, u: Usage) => (
        <TableRow key={key} className="bg-muted/40 hover:bg-muted/40"><TableCell className="first:pl-10">{name}{narrow(u)}</TableCell>{figures(u)}</TableRow>
    );
    return (
        <div className="overflow-x-auto rounded-lg border bg-card">
            {/* design-ok: not a Table, which on a phone makes a card of each row: a customer and what is under it stay together. */}
            <table className="w-full text-sm">
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('res.ch.customer')}</TableHead>
                        <TableHead className={wide}>{t('res.ch.sessions')}</TableHead>
                        <TableHead className={wide}>{t('res.ch.hours')}</TableHead>
                        <TableHead className={wide}>{t('res.ch.energy')}</TableHead>
                        <TableHead className={wide}>{t('res.ch.time')}</TableHead>
                        <TableHead className={figure}>{t('res.ch.total')}</TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {report.by_customer.map((c) => {
                        const name = c.customer || t('res.ch.kpi.unattributed');
                        const isOpen = open === c.customer;
                        return (
                            <Fragment key={c.customer}>
                                <TableRow className={cn(!c.customer && 'border-t-2')}>
                                    <TableCell>
                                        <button type="button" aria-expanded={isOpen} aria-label={t(isOpen ? 'res.ch.close' : 'res.ch.open', { name })} onClick={() => setOpen(isOpen ? null : c.customer)}
                                            className="flex min-h-8 w-full items-center gap-2 rounded-sm text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
                                            <ChevronDown className={cn('size-4 shrink-0 text-muted-foreground transition-transform', !isOpen && '-rotate-90')} aria-hidden />
                                            <span className="min-w-0">
                                                <span className={cn('break-words font-medium', !c.customer && 'text-muted-foreground')}>{name}</span>
                                                {!c.customer && <span className="block text-xs text-muted-foreground">{t('res.ch.unattributed_row')}</span>}
                                                {narrow(c)}
                                            </span>
                                        </button>
                                    </TableCell>
                                    {figures(c)}
                                </TableRow>
                                {isOpen && (
                                    <>
                                        {heading(t('res.ch.services'))}
                                        {c.lines.map((l) => detail(`s-${l.service}`, l.name || l.service, l))}
                                        {heading(t('res.ch.bookings'))}
                                        {report.by_booking.filter((b) => b.customer === c.customer).map((b) => detail(`b-${b.booking_id ?? b.resource}`,
                                            <>{b.booking_id === undefined ? t('res.ch.no_booking') : b.booking}{b.resource && <span className="text-muted-foreground"> ({b.resource})</span>}</>, b))}
                                    </>
                                )}
                            </Fragment>
                        );
                    })}
                </TableBody>
            </table>
        </div>
    );
}
