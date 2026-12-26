import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { AlertTriangle, ClipboardCheck, Plus } from '@/components/icons';

import { haccpApi, type HACCPRecord } from '@/api/compliance';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { fmtWhen } from '@/lib/mesFormat';
import { fmtLimits, fmtReading, fmtSpan } from './haccpText';
import PrintSheet from './PrintSheet';
import { usePrinting } from './usePrinting';
import VerificationDialog from './VerificationDialog';
import { stamp } from './stamp';

const None = () => <span className="text-muted-foreground">–</span>;

/** The register: every reading with the limits it was judged by, the holes in it, the checks made on the points. */
export default function HaccpRecords() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const printing = usePrinting();
    const [point, setPoint] = useState('');
    const [onlyOut, setOnlyOut] = useState(false);
    const [gapsOpen, setGapsOpen] = useState(false);
    const [verifying, setVerifying] = useState(false);
    const { data: list, isLoading, error, refetch } = useQuery({ queryKey: ['haccp-records'], queryFn: () => haccpApi.records(), refetchInterval: 30_000 });
    const { data: gaps = [] } = useQuery({ queryKey: ['haccp-gaps'], queryFn: haccpApi.gaps });
    const { data: vers = [] } = useQuery({ queryKey: ['haccp-verifications'], queryFn: haccpApi.verifications });
    const { data: ccps = [] } = useQuery({ queryKey: ['haccp-ccps'], queryFn: haccpApi.ccps });
    const unitOf = (id: number) => ccps.find((c) => c.id === id)?.unit ?? '';
    const nameOf = (id: number) => ccps.find((c) => c.id === id)?.name ?? t('compliance.audit.id_n', { id });
    const ofPoint = useMemo(() => (list ?? []).filter((r) => !point || String(r.ccp_id) === point), [list, point]);
    const shown = useMemo(() => (onlyOut ? ofPoint.filter((r) => !r.within) : ofPoint), [ofPoint, onlyOut]);
    const pager = usePagination(shown, 50);

    const result = (r: HACCPRecord) => (printing ? <span className={r.within ? undefined : 'font-semibold'}>{t(r.within ? 'haccp.within' : 'haccp.out')}</span> : r.within ? <StatusBadge tone="good">{t('haccp.within')}</StatusBadge> : <StatusBadge tone="critical">{t('haccp.out')}</StatusBadge>);

    const table = (rows: HACCPRecord[]) => (
        <Table>
            <TableHeader><TableRow>
                <TableHead>{t('compliance.when')}</TableHead><TableHead>{t('haccp.ccp')}</TableHead><TableHead className="text-right">{t('haccp.value')}</TableHead>
                <TableHead className="text-right">{t('haccp.limits')}</TableHead><TableHead>{t('haccp.result')}</TableHead><TableHead>{t('haccp.source')}</TableHead>
                <TableHead>{t('haccp.by')}</TableHead><TableHead>{t('haccp.note')}</TableHead>
            </TableRow></TableHeader>
            <TableBody>
                {rows.map((r) => (
                    <TableRow key={r.id}>
                        <TableCell className="whitespace-nowrap">{stamp(r.at)}</TableCell>
                        <TableCell className="font-medium">{r.ccp_name}</TableCell>
                        <TableCell className="whitespace-nowrap text-right" title={String(r.value)}>{fmtReading(r.value, lang, r)} <span className="text-xs text-muted-foreground">{unitOf(r.ccp_id)}</span></TableCell>
                        <TableCell className="whitespace-nowrap text-right text-muted-foreground">{fmtLimits(r, lang, t)}</TableCell>
                        <TableCell>{result(r)}</TableCell>
                        <TableCell>{t(`haccp.src.${r.source}`)}</TableCell>
                        <TableCell>{r.source === 'manual' && r.recorded_by ? r.recorded_by : <None />}</TableCell>
                        <TableCell className="max-w-64">{r.note || <None />}</TableCell>
                    </TableRow>
                ))}
            </TableBody>
        </Table>
    );

    const phoneList = (rows: HACCPRecord[]) => (
        <ul className="divide-y sm:hidden">
            {rows.map((r) => (
                <li key={r.id} className="space-y-1 px-4 py-3 text-sm">
                    <div className="flex items-baseline justify-between gap-3"><span className="min-w-0 font-medium">{r.ccp_name}</span><span className="shrink-0 text-base font-semibold">{fmtReading(r.value, lang, r)} <span className="text-xs font-normal text-muted-foreground">{unitOf(r.ccp_id)}</span></span></div>
                    <div className="flex items-center justify-between gap-3">{result(r)}<span className="text-muted-foreground">{t('haccp.limit')} {fmtLimits(r, lang, t)} {unitOf(r.ccp_id)}</span></div>
                    <p className="text-xs text-muted-foreground">{[stamp(r.at), t(`haccp.src.${r.source}`), r.source === 'manual' && r.recorded_by].filter(Boolean).join(', ')}</p>
                    {r.note && <p>{r.note}</p>}
                </li>
            ))}
        </ul>
    );

    return (
        <div className="space-y-6">
            {gaps.length > 0 && (
                <Alert variant="warning">
                    <AlertTriangle />
                    <div className="space-y-2">
                        <p>{t('haccp.gaps', { count: gaps.length })} <button type="button" className="font-medium text-primary hover:underline" aria-expanded={gapsOpen} onClick={() => setGapsOpen(!gapsOpen)}>{gapsOpen ? t('common.hide') : t('common.show')}</button></p>
                        {gapsOpen && (
                            <ul className="max-h-64 max-w-2xl divide-y overflow-auto">
                                {gaps.map((g, i) => (
                                    <li key={i} className="flex flex-wrap justify-between gap-x-6 py-1">
                                        <span className="font-medium">{nameOf(g.ccp_id)}</span><span>{t('haccp.gap_line', { from: fmtWhen(g.from), to: fmtWhen(g.to), time: fmtSpan(g.minutes, lang) })}</span>
                                    </li>
                                ))}
                            </ul>
                        )}
                    </div>
                </Alert>
            )}
            <div className="space-y-3">
                <Toolbar>
                    <NativeSelect className="w-full sm:w-64" aria-label={t('haccp.ccp')} value={point} onChange={(e) => { setPoint(e.target.value); pager.setPage(0); }}>
                        <option value="">{t('haccp.all_points')}</option>
                        {ccps.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
                    </NativeSelect>
                    <FilterChip pressed={onlyOut} onPressedChange={(v) => { setOnlyOut(v); pager.setPage(0); }} count={list ? ofPoint.filter((r) => !r.within).length : undefined}>{t('haccp.only_out')}</FilterChip>
                    <p className="text-sm text-muted-foreground sm:ml-auto">{t('haccp.records_hint')} <Link className="font-medium text-primary hover:underline" to="/reports">{t('haccp.records_report')}</Link></p>
                </Toolbar>
                <QueryState isLoading={isLoading} error={list ? undefined : error} onRetry={() => void refetch()}>
                    <div className="rounded-lg border bg-card">
                        {shown.length === 0 ? <EmptyState icon={ClipboardCheck} title={t('haccp.no_records')} description={list?.length ? undefined : t('haccp.no_records_hint')} /> : <>{phoneList(pager.visible)}<div className="max-sm:hidden">{table(pager.visible)}</div></>}
                        {shown.length > pager.pageSize && <div className="border-t px-3"><DataTablePagination {...pager} /></div>}
                    </div>
                </QueryState>
            </div>
            {ccps.length > 0 && (
                <Section title={t('haccp.verifications')} description={t('haccp.ver.help')} actions={<Button size="sm" variant="outline" onClick={() => setVerifying(true)}><Plus className="size-4" aria-hidden /> {t('haccp.ver.new')}</Button>}>
                    {vers.length === 0 ? <p className="rounded-lg border bg-card px-4 py-6 text-center text-sm text-muted-foreground">{t('haccp.ver.none')}</p> : <div className="rounded-lg border bg-card">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('compliance.when')}</TableHead><TableHead>{t('haccp.ccp')}</TableHead><TableHead>{t('haccp.kind_label')}</TableHead>
                                <TableHead>{t('haccp.result')}</TableHead><TableHead>{t('haccp.by')}</TableHead><TableHead>{t('haccp.note')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {vers.map((v) => (
                                    <TableRow key={v.id}>
                                        <TableCell className="whitespace-nowrap">{stamp(v.verified_at)}</TableCell>
                                        <TableCell className="font-medium">{v.ccp_name}</TableCell>
                                        <TableCell>{t(`haccp.ver_kind.${v.kind}`, { defaultValue: v.kind })}</TableCell>
                                        <TableCell><StatusBadge tone={v.result === 'ok' ? 'good' : 'critical'}>{t(`haccp.ver_result.${v.result}`)}</StatusBadge></TableCell>
                                        <TableCell>{v.verified_by}</TableCell>
                                        <TableCell>{v.note || <None />}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>}
                </Section>
            )}
            {verifying && <VerificationDialog ccps={ccps} point={point ? Number(point) : undefined} onClose={() => setVerifying(false)} />}
            {printing && <PrintSheet title={t('compliance.record_type.haccp_log')} facts={[[t('haccp.ccp'), point ? nameOf(Number(point)) : t('haccp.all_points')], [t('haccp.tab.records'), shown.length], [t('haccp.gaps_label'), gaps.length]]}>{table(shown)}</PrintSheet>}
        </div>
    );
}
