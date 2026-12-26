import { useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeftRight, Plus } from '@/components/icons';
import { mesApi, type Connector } from '@/api/mes';
import { ConnectionTestDialog } from '@/components/erp/ConnectionTestDialog';
import { ConnectorDialog } from '@/components/erp/ConnectorDialog';
import { ExchangePanel } from '@/components/erp/ExchangePanel';
import { KIND_LABELS } from '@/components/erp/kinds';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented } from '@/components/ui/filters';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { fmtNum, fmtWhen } from '@/lib/mesFormat';
import { useAuthStore } from '@/stores/useAuthStore';

const blank = (): Partial<Connector> => ({
    kind: 'csv', enabled: true, interval_s: 0, config: { delimiter: ';', confirm_on: 'closed' }, mapping: { orders: {}, confirmations: {} },
});

const ErpConnectorsPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const admin = useAuthStore().isAdmin();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['mes-erp'], queryFn: mesApi.connectors, refetchInterval: 30_000 });
    const list = data ?? [];
    const [edit, setEdit] = useState<Partial<Connector> | null>(null);
    const [runsOf, setRunsOf] = useState<Connector | null>(null);
    const [testOf, setTestOf] = useState<Connector | null>(null);
    const [view, setView] = useState<'connectors' | 'open' | 'all'>('connectors');
    const problems = list.reduce((n, c) => n + (c.problems ?? 0), 0);
    const fileRef = useRef<HTMLInputElement>(null);
    const [importTo, setImportTo] = useState<number | null>(null);
    const refresh = () => void qc.invalidateQueries({ queryKey: ['mes-erp'] });

    const run = useMutation({
        mutationFn: (id: number) => mesApi.runConnector(id),
        onSuccess: (r) => {
            refresh();
            showApiSuccess(t('mes.erp.ran'), r.results.map((x) => t(`mes.erp.result_${x.direction}`,
                { created: x.created, updated: x.updated, skipped: x.skipped, errors: x.errors })).join(' '));
        },
        onError: (e) => showApiError(e, t('mes.erp.run_failed')),
    });
    const importCSV = useMutation({
        mutationFn: ({ id, file }: { id: number; file: File }) => mesApi.importCSV(id, file),
        onSuccess: (r) => { refresh(); showApiSuccess(t('mes.erp.imported', { created: r.created, updated: r.updated, skipped: r.skipped, errors: r.errors }), r.messages?.join('; ')); },
        onError: (e) => showApiError(e, t('mes.erp.import_failed')),
    });
    const exportCSV = async (c: Connector) => {
        try {
            saveBlob(await mesApi.exportCSV(c.id, true), `confirmations-${c.name}.csv`);
            refresh();
        } catch (e) {
            showApiError(e, t('mes.erp.export_failed'));
        }
    };
    const del = useMutation({
        mutationFn: (id: number) => mesApi.deleteConnector(id),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('mes.erp.delete_failed')),
    });
    const askDelete = async (c: Connector) => {
        if (await confirmAction({ title: t('mes.erp.delete_confirm', { name: c.name }), description: t('mes.erp.delete_desc'), destructive: true })) del.mutate(c.id);
    };

    const schedule = (s: number) => (!s ? t('mes.erp.manual')
        : s < 60 ? t('mes.erp.every_seconds', { seconds: s })
            : t('mes.erp.every', { minutes: Math.round(s / 60) }));
    const add = admin ? <Button onClick={() => setEdit(blank())}><Plus size={16} aria-hidden /> {t('mes.erp.new')}</Button> : undefined;

    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('mes.erp.title')} description={t('mes.erp.subtitle')} actions={list.length > 0 && view === 'connectors' ? add : undefined} />
            {list.length > 0 && (
                <Segmented className="max-w-full sm:w-fit" label={t('erpx.view')} value={view} onValueChange={setView} options={[
                    { value: 'connectors', label: t('erpx.connectors') },
                    { value: 'open', label: problems ? t('erpx.open_count', { count: problems }) : t('erpx.open') },
                    { value: 'all', label: t('erpx.all') },
                ]} />
            )}
            <input ref={fileRef} type="file" accept=".csv,text/csv" className="hidden" onChange={(e) => {
                const f = e.target.files?.[0];
                if (f && importTo !== null) importCSV.mutate({ id: importTo, file: f });
                e.target.value = '';
            }} />
            {view !== 'connectors' && <ExchangePanel key={view} open={view === 'open'} connectors={list} admin={admin} />}
            {view === 'connectors' && <QueryState isLoading={isLoading} error={data ? undefined : error} onRetry={() => void refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card">
                    {list.length === 0 ? (
                        <EmptyState icon={ArrowLeftRight} title={t('mes.erp.empty')} description={t('mes.erp.empty_hint')} action={add} />
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('mes.erp.name')}</TableHead>
                                    <TableHead>{t('mes.erp.kind')}</TableHead>
                                    <TableHead>{t('mes.erp.schedule')}</TableHead>
                                    <TableHead>{t('mes.erp.last_run')}</TableHead>
                                    <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {list.map((c) => (
                                    <TableRow key={c.id}>
                                        <TableCell className="align-top font-medium">{c.name}</TableCell>
                                        <TableCell className="align-top">{KIND_LABELS[c.kind] ?? c.kind}</TableCell>
                                        <TableCell className="align-top">{c.enabled ? schedule(c.interval_s) : <StatusBadge tone="neutral">{t('mes.erp.disabled')}</StatusBadge>}</TableCell>
                                        <TableCell className="align-top">
                                            <div className="min-w-0">
                                                {c.last_status ? (
                                                    <div className="flex flex-wrap items-center gap-2 max-sm:justify-end">
                                                        <StatusBadge tone={c.last_status === 'ok' ? 'good' : 'critical'}>{c.last_status === 'ok' ? t('mes.erp.run_ok') : t('mes.erp.run_ko')}</StatusBadge>
                                                        {fmtWhen(c.last_run_at)}
                                                    </div>
                                                ) : <span className="text-muted-foreground">{t('mes.erp.never_run')}</span>}
                                                {!!c.problems && <Button variant="link" className="h-auto p-0 text-xs" onClick={() => setView('open')}>{t('erpx.problems', { count: c.problems })}</Button>}
                                                {c.last_error && <p className="mt-1 max-w-96 break-words text-xs text-muted-foreground">{c.last_error}</p>}
                                            </div>
                                        </TableCell>
                                        <TableCell className="align-top">
                                            <RowActions label={c.name} actions={[
                                                ...(admin ? [{ id: 'run', label: t('mes.erp.run_now'), onSelect: () => run.mutate(c.id), disabled: run.isPending },
                                                    { id: 'test', label: t('erpx.test.action'), onSelect: () => setTestOf(c) }] : []),
                                                { id: 'runs', label: t('mes.erp.runs'), onSelect: () => setRunsOf(c) },
                                                ...(admin ? [
                                                    { id: 'import', label: t('mes.erp.import_csv'), onSelect: () => { setImportTo(c.id); fileRef.current?.click(); }, separatorBefore: true },
                                                    { id: 'export', label: t('mes.erp.export_csv'), onSelect: () => void exportCSV(c) },
                                                    { id: 'edit', label: t('common.edit'), onSelect: () => setEdit({ ...c, secret: undefined }), separatorBefore: true },
                                                    { id: 'delete', label: t('common.delete'), onSelect: () => void askDelete(c), destructive: true },
                                                ] : []),
                                            ]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>}
            {testOf && <ConnectionTestDialog connector={testOf} onClose={() => setTestOf(null)} />}
            {runsOf && <RunsDialog connector={runsOf} onClose={() => setRunsOf(null)} />}
            {edit && <ConnectorDialog initial={edit} onClose={() => setEdit(null)} />}
        </div>
    );
};

function RunsDialog({ connector, onClose }: { connector: Connector; onClose: () => void }) {
    const { t } = useTranslation();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['mes-erp-runs', connector.id], queryFn: () => mesApi.runs(connector.id) });
    const figures = ['created', 'updated', 'skipped', 'errors'] as const;
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-h-[90dvh] max-w-3xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('mes.erp.runs_of', { name: connector.name })}</DialogTitle>
                    <DialogDescription>{t('mes.erp.runs_desc')}</DialogDescription>
                </DialogHeader>
                <QueryState isLoading={isLoading} error={data ? undefined : error} onRetry={() => void refetch()}>
                    {data?.length ? (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('mes.erp.run_when')}</TableHead>
                                    <TableHead>{t('mes.erp.run_what')}</TableHead>
                                    {figures.map((f) => <TableHead key={f} className="text-right">{t(`mes.erp.run_${f}`)}</TableHead>)}
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {data.map((r) => (
                                    <TableRow key={r.id}>
                                        <TableCell className="align-top whitespace-nowrap">{fmtWhen(r.started_at)}</TableCell>
                                        <TableCell className="align-top">
                                            <div className="min-w-0">
                                                {r.direction === 'import' ? t('mes.erp.dir_import') : r.direction === 'export' ? t('mes.erp.dir_export') : r.direction}
                                                {r.detail && <p className="max-w-72 break-words text-xs text-muted-foreground">{r.detail}</p>}
                                            </div>
                                        </TableCell>
                                        {figures.map((f) => <TableCell key={f} className={f === 'errors' && r.errors ? 'text-right align-top font-medium text-status-critical' : 'text-right align-top'}>{fmtNum(r[f])}</TableCell>)}
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    ) : <p className="py-8 text-center text-sm text-muted-foreground">{t('mes.erp.runs_empty')}</p>}
                </QueryState>
            </DialogContent>
        </Dialog>
    );
}

export default ErpConnectorsPage;
