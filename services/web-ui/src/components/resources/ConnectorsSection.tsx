// Where the bookings come from when nobody types them, for the
// administrators: the connectors with their last run, and the address
// another system sends them to by itself.
import { useRef, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Copy, Pencil, Plus, Trash2 } from '@/components/icons';

import { resourcesApi, type Connector, type ImportResult } from '@/api/resources';
import { Section } from '@/components/verticals/kit';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { lastRun } from '@/lib/resources';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { ConnectorDialog } from './ConnectorDialog';
import { useReread } from './useResources';

const RUN_TONE = { never: 'neutral', failed: 'critical', errors: 'warning', ok: 'good' } as const;

export function ConnectorsSection() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const reread = useReread();
    const list = useQuery({ queryKey: ['resources', selectedOrgId, 'connectors'], queryFn: resourcesApi.connectors, refetchInterval: 30_000 });
    const [editing, setEditing] = useState<Connector | 'new' | null>(null);
    const [result, setResult] = useState<ImportResult | null>(null);
    const file = useRef<HTMLInputElement>(null);
    const [importing, setImporting] = useState<Connector | null>(null);
    // A run that failed is on the connector's line too: read again either way.
    const read = useMutation({
        mutationFn: ({ c, f }: { c: Connector; f?: File }) => (f ? resourcesApi.importFile(c.id, f) : resourcesApi.runConnector(c.id)),
        onSuccess: setResult,
        onError: (e) => showApiError(e, t('res.conn.failed_run')),
        onSettled: reread,
    });
    const remove = useMutation({
        mutationFn: (id: number) => resourcesApi.removeConnector(id),
        onSuccess: () => { reread(); showApiSuccess(t('res.deleted')); },
        onError: (e) => showApiError(e),
    });
    const askRemove = async (c: Connector) => {
        if (await confirmAction({ title: t('res.conn.delete_title', { name: c.name }), description: t('res.conn.delete_help'), destructive: true })) remove.mutate(c.id);
    };
    return (
        <>
            <Section title={t('res.conn.title')} description={t('res.conn.help')}
                actions={<Button size="sm" variant="outline" onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden /> {t('res.conn.new')}</Button>}>
                <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} errorTitle={t('res.conn.load_failed')}>
                    {list.data?.length === 0 ? <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">{t('res.conn.empty')}</p> : (
                        <ul className="divide-y rounded-md border bg-card">
                            {(list.data ?? []).map((c) => {
                                const run = lastRun(c.last_status);
                                const pulls = c.kind === 'rest' && !!c.config.url;
                                return (
                                    <li key={c.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 p-3">
                                        <div className="min-w-0 basis-full sm:basis-52">
                                            <p className="break-words text-sm font-medium">{c.name}</p>
                                            <p className="text-xs text-muted-foreground">
                                                {t(`res.conn.kinds.${c.kind}`)}{pulls && `, ${c.config.interval_min ? t('res.conn.every', { n: c.config.interval_min }) : t('res.conn.by_hand')}`}
                                            </p>
                                        </div>
                                        <div className="min-w-0 flex-1 basis-60 space-y-1">
                                            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                                                {!c.enabled && <StatusBadge tone="neutral" dot={false}>{t('res.conn.off')}</StatusBadge>}
                                                <StatusBadge tone={RUN_TONE[run.state]}>{t(`res.conn.${run.state}`)}</StatusBadge>
                                                {c.last_run_at && <span className="text-xs text-muted-foreground">{new Date(c.last_run_at).toLocaleString(i18n.language, { dateStyle: 'short', timeStyle: 'short' })}</span>}
                                            </div>
                                            {run.counts && <p className="text-xs text-muted-foreground">{t('res.conn.counts', run.counts)}</p>}
                                            {run.note && <p className="break-words text-xs text-status-critical">{run.note}</p>}
                                        </div>
                                        <div className="flex flex-wrap items-center gap-1">
                                            {pulls && <Button size="sm" variant="outline" disabled={read.isPending} aria-label={t('res.conn.run_name', { name: c.name })} onClick={() => read.mutate({ c })}>{t('res.conn.run')}</Button>}
                                            <Button size="sm" variant="outline" disabled={read.isPending} aria-label={t('res.conn.import_name', { name: c.name })}
                                                onClick={() => { setImporting(c); file.current?.click(); }}>{t('res.conn.import')}</Button>
                                            <Button size="icon" variant="ghost" aria-label={`${t('common.edit')} ${c.name}`} onClick={() => setEditing(c)}><Pencil className="size-4" aria-hidden /></Button>
                                            <Button size="icon" variant="ghost" aria-label={`${t('common.delete')} ${c.name}`} onClick={() => void askRemove(c)}><Trash2 className="size-4" aria-hidden /></Button>
                                        </div>
                                    </li>
                                );
                            })}
                        </ul>
                    )}
                </QueryState>
                {/* CSV or JSON, as the connector reads them: the server says when it is not. */}
                <input ref={file} type="file" accept=".csv,.txt,.json,text/csv,application/json" className="hidden" aria-hidden tabIndex={-1} data-testid="import-file"
                    onChange={(e) => {
                        const f = e.target.files?.[0];
                        if (f && importing) read.mutate({ c: importing, f });
                        e.target.value = '';
                    }} />
            </Section>
            <PushSection connectors={list.data ?? []} />
            {editing && <ConnectorDialog connector={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
            {result && <ResultDialog result={result} onClose={() => setResult(null)} />}
        </>
    );
}

function ResultDialog({ result, onClose }: { result: ImportResult; onClose: () => void }) {
    const { t } = useTranslation();
    const { records, created, updated, unchanged, errors, notes = [], unknown_resources: unknown = [] } = result;
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('res.conn.result')}</DialogTitle>
                    <DialogDescription>{t('res.conn.counts', { records, created, updated, unchanged, errors })}</DialogDescription>
                </DialogHeader>
                {unknown.length > 0 && (
                    <p role="status" className="break-words rounded-md border border-status-warning/50 bg-status-warning/10 px-3 py-2 text-sm">
                        {t('res.conn.unknown', { codes: unknown.join(', ') })}
                    </p>
                )}
                {notes.length > 0 && (
                    <div>
                        <p className="mb-1 text-sm font-semibold">{t('res.conn.result_notes')}</p>
                        <ul className="max-h-72 divide-y overflow-y-auto rounded-md border text-sm">
                            {notes.map((n) => <li key={n} className="break-words px-3 py-2">{n}</li>)}
                        </ul>
                    </div>
                )}
                <DialogFooter><Button onClick={onClose}>{t('common.close')}</Button></DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function PushSection({ connectors }: { connectors: Connector[] }) {
    const { t } = useTranslation();
    const base = `${window.location.origin}/api/resources/ingest`;
    const example = `curl -X POST ${base}/bookings \\
  -H "X-API-Key: $API_KEY" -H "Content-Type: application/json" \\
  -d '[{"external_id": "4711", "resource": "ROOM-1", "start": "2026-10-05T09:00:00+02:00", "end": "2026-10-05T11:00:00+02:00", "title": "Workshop", "customer": "Acme"}]'`;
    const copy = () => {
        // Without https the browser has no clipboard: the address is on screen.
        void navigator.clipboard?.writeText(`${base}/bookings`).then(() => showApiSuccess(t('res.push.copied')), () => {});
    };
    return (
        <Section title={t('res.push.title')} description={t('res.push.help')}
            actions={<Button asChild size="sm" variant="outline"><Link to="/settings/security/api-keys">{t('res.push.keys')}</Link></Button>}>
            <div className="space-y-3 rounded-md border bg-card p-3 text-sm">
                <div>
                    <p className="text-xs text-muted-foreground">{t('res.push.address')}</p>
                    <div className="flex items-center gap-2">
                        <code className="min-w-0 flex-1 break-all text-xs">POST {base}/bookings</code>
                        <Button size="icon" variant="ghost" aria-label={t('res.push.copy')} onClick={copy}><Copy className="size-4" aria-hidden /></Button>
                    </div>
                </div>
                {connectors.length > 0 && (
                    <div>
                        <p className="text-xs text-muted-foreground">{t('res.push.own')}</p>
                        <ul className="space-y-1">
                            {connectors.map((c) => <li key={c.id} className="break-all"><code className="text-xs">POST {base}/connectors/{c.id}</code> <span className="text-xs text-muted-foreground">({c.name})</span></li>)}
                        </ul>
                    </div>
                )}
                <div>
                    <p className="mb-1 text-xs text-muted-foreground">{t('res.push.example')}</p>
                    <pre className="overflow-x-auto rounded-md bg-muted p-3 text-xs">{example}</pre>
                </div>
            </div>
        </Section>
    );
}
