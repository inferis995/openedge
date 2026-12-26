import { useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { auditApi } from '@/api/audit';
import { Users } from '@/components/icons';
import { Instant } from '@/components/trend/panels/StoredReadings';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { usePagination } from '@/hooks/useDataTable';
import { saveList } from '@/lib/historyCsv';
import { formatInstant } from '@/lib/historyFormat';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** As many as the server gives at once: when there are more, the most recent. */
const MOST = 500;
const KNOWN = ['login', 'logout'];

/** Who signed in, and what they changed. */
export function UsersTab({ span, tz }: { span: { from: number; to: number }; tz: string }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const [action, setAction] = useState('');
    const { data, error, isPlaceholderData, refetch } = useQuery({
        queryKey: ['history', 'users', orgId, span.from, span.to, action],
        queryFn: ({ signal }) => auditApi.getLogs({ start: new Date(span.from).toISOString(), end: new Date(span.to).toISOString(), action: action || undefined, limit: MOST }, signal),
        placeholderData: keepPreviousData, staleTime: 30_000, retry: 1,
    });
    const rows = data ?? [];
    const pager = usePagination(rows, 50);

    const named = (a: string) => (KNOWN.includes(a) ? t(`historyPage.action_${a}`) : a);
    const result = (ok: boolean) => t(ok ? 'historyPage.succeeded' : 'historyPage.refused');
    const save = () => saveList(t('historyPage.users_file'), [
        [`${t('historyPage.when')} (${tz})`, t('historyPage.user'), t('historyPage.action'), t('historyPage.address'), t('historyPage.result')],
        ...rows.map((l) => [formatInstant(Date.parse(l.created_at), tz, lang, 'second'), l.username, named(l.action), l.ip_address, result(l.success)]),
    ], lang, tz);

    return (
        <div className={cn('grid grid-cols-[minmax(0,1fr)] gap-3 transition-opacity', isPlaceholderData && 'opacity-60')} aria-busy={isPlaceholderData}>
            <Toolbar>
                <NativeSelect value={action} onChange={(e) => { setAction(e.target.value); pager.setPage(0); }} aria-label={t('historyPage.action')} className="max-sm:w-full">
                    <option value="">{t('historyPage.all_actions')}</option>
                    {KNOWN.map((a) => <option key={a} value={a}>{t(`historyPage.only_${a}`)}</option>)}
                </NativeSelect>
                <Button variant="outline" className="ml-auto" disabled={rows.length === 0} onClick={save}>{t('historyPage.save_csv')}</Button>
            </Toolbar>
            {rows.length >= MOST && <p className="text-sm text-status-warning">{t('historyPage.too_many', { n: MOST })}</p>}
            {error ? <ErrorState title={t('historyPage.users_failed')} error={error} onRetry={() => void refetch()} />
                : !data ? <PageSkeleton rows={8} />
                    : rows.length === 0 ? <div className="rounded-lg border bg-card"><EmptyState icon={Users} title={t('historyPage.users_none')} description={t('historyPage.users_none_help')} /></div>
                        : (
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('historyPage.when')}</TableHead>
                                            <TableHead>{t('historyPage.user')}</TableHead>
                                            <TableHead>{t('historyPage.action')}</TableHead>
                                            <TableHead>{t('historyPage.address')}</TableHead>
                                            <TableHead>{t('historyPage.result')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {pager.visible.map((l) => (
                                            <TableRow key={l.id}>
                                                <TableCell className="whitespace-nowrap tabular-nums"><Instant ms={Date.parse(l.created_at)} tz={tz} /></TableCell>
                                                <TableCell className="font-medium">{l.username}</TableCell>
                                                <TableCell className="break-all">{named(l.action)}</TableCell>
                                                <TableCell className="tabular-nums text-muted-foreground">{l.ip_address}</TableCell>
                                                <TableCell><StatusBadge tone={l.success ? 'good' : 'critical'}>{result(l.success)}</StatusBadge></TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
            <DataTablePagination {...pager} />
        </div>
    );
}
