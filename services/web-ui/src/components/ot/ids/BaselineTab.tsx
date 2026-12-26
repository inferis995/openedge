// The expected behaviour of the plant's network (docs/modules/OT_IDS.md): what
// the sensors learned and what a person accepted.
import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Network, Trash2 } from '@/components/icons';
import { idsApi, type BaselineEntry } from '@/api/otIdsRisk';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { usePagination } from '@/hooks/useDataTable';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtDay, fmtNum } from '@/lib/mesFormat';
import { BASELINE_KINDS, hoursText, protocolLabel } from '@/lib/otIdsRisk';
import { HostCell } from '@/components/ot/ids/HostCell';

const none = <span className="text-muted-foreground">–</span>;

export function BaselineTab({ org, writer }: { org: number; writer: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [kind, setKind] = useState('');
    const [origin, setOrigin] = useState('');
    const [q, setQ] = useState('');
    const list = useQuery({ queryKey: ['otids', 'baseline', org, kind, origin, q], queryFn: () => idsApi.baseline(org, { kind, origin, q, limit: 1000 }),
        placeholderData: (prev, was) => (was?.queryKey[2] === org ? prev : undefined) });
    const rows = useMemo(() => list.data?.entries ?? [], [list.data]);
    const page = usePagination(rows, 25);
    const filtered = !!(kind || origin || q);
    const remove = async (e: BaselineEntry) => {
        if (!(await confirmAction({ title: t('otids.baseline_delete_q'), description: t('otids.baseline_delete_help'), destructive: true }))) return;
        try { await idsApi.removeBaseline(org, e.id); void qc.invalidateQueries({ queryKey: ['otids'] }); } catch (err) { showApiError(err, t('otids.act_failed')); }
    };
    const what = (e: BaselineEntry) => [
        e.name || e.code,
        protocolLabel(e.protocol),
        e.port ? t('otids.port', { port: e.port, transport: e.transport.toUpperCase() }) : '',
    ].filter(Boolean).join(', ');
    return (
        <div className="space-y-4">
            <p className="max-w-[90ch] text-sm text-muted-foreground">{t('otids.baseline_help')}</p>
            <Toolbar>
                <SearchInput value={q} onValueChange={setQ} placeholder={t('otids.f.search')} />
                <Segmented value={origin} onValueChange={setOrigin} label={t('otids.f.origin')} options={[
                    { value: '', label: t('otids.f.any_origin') },
                    { value: 'learned', label: t('otids.many.learned') },
                    { value: 'accepted', label: t('otids.many.accepted') },
                ]} />
                <NativeSelect aria-label={t('otids.f.kind')} value={kind} onChange={(e) => setKind(e.target.value)}>
                    <option value="">{t('otids.f.any_kind')}</option>
                    {BASELINE_KINDS.map((x) => <option key={x} value={x}>{t(`otids.bkind.${x}`)}</option>)}
                </NativeSelect>
            </Toolbar>
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? (
                    <div className="rounded-lg border bg-card">
                        <EmptyState icon={Network} title={t(filtered ? 'empty.no_match' : 'otids.baseline_empty')} description={filtered ? undefined : t('otids.baseline_empty_help')}
                            action={filtered ? <Button variant="outline" onClick={() => { setKind(''); setOrigin(''); setQ(''); }}>{t('tagsPage.clear_filters')}</Button> : undefined} />
                    </div>
                ) : (
                    <>
                        <div className="overflow-hidden rounded-lg border bg-card"><Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('otids.col.expected')}</TableHead><TableHead>{t('otids.col.from')}</TableHead><TableHead>{t('otids.col.to')}</TableHead>
                                <TableHead>{t('otids.col.hours')}</TableHead><TableHead className="text-right">{t('otids.col.count')}</TableHead>
                                <TableHead>{t('otids.f.origin')}</TableHead><TableHead>{t('otids.col.last')}</TableHead>
                                {writer && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                            </TableRow></TableHeader>
                            <TableBody>{page.visible.map((e) => (
                                <TableRow key={e.id}>
                                    <TableCell><div><span className="font-medium">{t(`otids.bkind.${e.kind}`)}</span>
                                        {(e.protocol || e.name || e.code) && <span className="block text-xs text-muted-foreground">{what(e)}{e.category && ` (${t(`otids.cat.${e.category}`, { defaultValue: e.category })})`}</span>}</div></TableCell>
                                    <TableCell>{e.kind === 'device' ? <HostCell ip={e.key.replace(/^(mac|ip):/, '')} name={e.src_name || e.name} /> : <HostCell ip={e.src_ip} name={e.src_name} />}</TableCell>
                                    <TableCell>{e.dst_ip === '*' ? t('otids.broadcast') : <HostCell ip={e.dst_ip} name={e.dst_name} />}</TableCell>
                                    <TableCell>{hoursText(e.hours) || none}</TableCell>
                                    <TableCell className="text-right">{fmtNum(e.count)}</TableCell>
                                    <TableCell><div>{t(`otids.origin.${e.origin}`)}{(e.note || e.created_by) && e.origin === 'accepted' && <span className="block max-w-64 text-xs text-muted-foreground">{e.note || e.created_by}</span>}</div></TableCell>
                                    <TableCell className="whitespace-nowrap">{fmtDay(e.last_seen)}</TableCell>
                                    {writer && <TableCell><RowActions label={t(`otids.bkind.${e.kind}`)} actions={[{ id: 'delete', label: t('otids.baseline_delete'), icon: Trash2, destructive: true, onSelect: () => void remove(e) }]} /></TableCell>}
                                </TableRow>
                            ))}</TableBody>
                        </Table></div>
                        <DataTablePagination {...page} />
                        {(list.data?.total ?? 0) > rows.length && <p className="text-xs text-muted-foreground">{t('otids.more', { shown: rows.length, total: list.data?.total })}</p>}
                    </>
                )}
            </QueryState>
        </div>
    );
}
