import { useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeftRight, Plus, Pencil, Trash2, Play, Upload, Download } from 'lucide-react';

import { mesApi, type Connector } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { confirmAction } from '@/lib/confirm';
import { Field, NativeSelect } from '@/components/mes/common';
import { fmtTime } from '@/lib/mesFormat';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';

const ErpConnectorsPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data: list = [] } = useQuery({ queryKey: ['mes-erp'], queryFn: mesApi.connectors, refetchInterval: 30_000 });
    const { data: fields } = useQuery({ queryKey: ['mes-erp-fields'], queryFn: mesApi.erpFields });
    const [edit, setEdit] = useState<Partial<Connector> | null>(null);
    const [runsOf, setRunsOf] = useState<number | null>(null);
    const fileRef = useRef<HTMLInputElement>(null);
    const [importTo, setImportTo] = useState<number | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-erp'] });
    const { data: runs = [] } = useQuery({ queryKey: ['mes-erp-runs', runsOf], queryFn: () => mesApi.runs(runsOf!), enabled: runsOf !== null });

    const save = useMutation({
        mutationFn: () => mesApi.saveConnector(edit!),
        onSuccess: () => { refresh(); setEdit(null); },
        onError: (e) => showApiError(e, t('mes.erp.save_failed')),
    });
    const run = useMutation({
        mutationFn: (id: number) => mesApi.runConnector(id),
        onSuccess: (r) => {
            refresh();
            showApiSuccess(t('mes.erp.ran'), r.results.map((x) => `${x.direction}: +${x.created} ~${x.updated} =${x.skipped} !${x.errors}`).join(' · '));
        },
        onError: (e) => showApiError(e, t('mes.erp.run_failed')),
    });
    const importCSV = useMutation({
        mutationFn: (f: File) => mesApi.importCSV(importTo!, f),
        onSuccess: (r) => { refresh(); showApiSuccess(t('mes.erp.imported', { created: r.created, updated: r.updated, skipped: r.skipped, errors: r.errors }), r.messages?.join('; ')); },
        onError: (e) => showApiError(e, t('mes.erp.import_failed')),
    });
    const exportCSV = async (c: Connector, mark: boolean) => {
        try {
            saveBlob(await mesApi.exportCSV(c.id, mark), `confirmations-${c.name}.csv`);
            if (mark) refresh();
        } catch (e) {
            showApiError(e, t('mes.erp.export_failed'));
        }
    };
    const del = useMutation({ mutationFn: (id: number) => mesApi.deleteConnector(id), onSuccess: refresh });
    const mapping = (side: 'orders' | 'confirmations', field: string) => edit?.mapping?.[side]?.[field] ?? '';
    const setMapping = (side: 'orders' | 'confirmations', field: string, v: string) => {
        // The other sections (the routing's operations) stay as they are.
        const m = { ...(edit?.mapping ?? {}), orders: { ...(edit?.mapping?.orders ?? {}) }, confirmations: { ...(edit?.mapping?.confirmations ?? {}) } };
        if (v) m[side][field] = v; else delete m[side][field];
        setEdit({ ...edit, mapping: m });
    };
    const cfg = edit?.config ?? {};
    const setCfg = (p: Partial<Connector['config']>) => setEdit({ ...edit, config: { ...cfg, ...p } });

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('mes.erp.title')}
                icon={ArrowLeftRight}
                description={t('mes.erp.subtitle')}
                actions={<>
                {isAdmin() && <Button className="gap-2" onClick={() => setEdit({ kind: 'csv', enabled: true, interval_s: 0, config: { delimiter: ';', confirm_on: 'closed' }, mapping: { orders: {}, confirmations: {} } })}><Plus size={16} /> {t('mes.erp.new')}</Button>}
                </>}
            />
            <input ref={fileRef} type="file" accept=".csv,text/csv" className="hidden" onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) importCSV.mutate(f);
                e.target.value = '';
            }} />
            {list.length === 0 ? <EmptyState icon={ArrowLeftRight} className="rounded-lg border bg-card" title={t('mes.erp.empty')} description={t('mes.erp.empty_hint')}
                action={isAdmin() ? <Button size="sm" className="gap-2" onClick={() => setEdit({ kind: 'csv', enabled: true, interval_s: 0, config: { delimiter: ';', confirm_on: 'closed' }, mapping: { orders: {}, confirmations: {} } })}><Plus size={14} /> {t('mes.erp.new')}</Button> : undefined} /> : (
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('mes.erp.name')}</TableHead>
                                <TableHead>{t('mes.erp.kind')}</TableHead>
                                <TableHead>{t('mes.erp.schedule')}</TableHead>
                                <TableHead>{t('mes.erp.last_run')}</TableHead>
                                <TableHead />
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {list.map((c) => (
                                <TableRow key={c.id}>
                                    <TableCell className="font-medium">{c.name}{!c.enabled && <Badge variant="outline" className="ml-2">{t('mes.off')}</Badge>}</TableCell>
                                    <TableCell>{c.kind.toUpperCase()}</TableCell>
                                    <TableCell>{c.interval_s ? t('mes.erp.every', { minutes: Math.round(c.interval_s / 60) }) : t('mes.erp.manual')}</TableCell>
                                    <TableCell>
                                        <button type="button" className="text-left text-sm underline-offset-2 hover:underline" onClick={() => setRunsOf(c.id)}>
                                            {fmtTime(c.last_run_at)} {c.last_status && <Badge className={`ml-1 border-none ${c.last_status === 'ok' ? 'bg-status-good/15 text-status-good' : 'bg-status-critical/15 text-status-critical'}`}>{c.last_status}</Badge>}
                                        </button>
                                        {c.last_error && <div className="text-xs text-status-critical">{c.last_error}</div>}
                                    </TableCell>
                                    <TableCell className="whitespace-nowrap text-right">
                                        {isAdmin() && (
                                            <>
                                                <Button size="icon" variant="ghost" title={t('mes.erp.run_now')} onClick={() => run.mutate(c.id)}><Play size={14} /></Button>
                                                <Button size="icon" variant="ghost" title={t('mes.erp.import_csv')} onClick={() => { setImportTo(c.id); fileRef.current?.click(); }}><Upload size={14} /></Button>
                                                <Button size="icon" variant="ghost" title={t('mes.erp.export_csv')} onClick={() => exportCSV(c, true)}><Download size={14} /></Button>
                                                <Button size="icon" variant="ghost" title={t('common.edit')} onClick={() => setEdit({ ...c, secret: undefined })}><Pencil size={14} /></Button>
                                                <Button size="icon" variant="ghost" title={t('common.delete')} onClick={async () => {
                                                    if (await confirmAction({ title: t('mes.erp.delete_confirm', { name: c.name }), destructive: true })) del.mutate(c.id);
                                                }}><Trash2 size={14} /></Button>
                                            </>
                                        )}
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}
            <Dialog open={runsOf !== null} onOpenChange={(o) => !o && setRunsOf(null)}>
                <DialogContent className="max-w-3xl">
                    <DialogHeader><DialogTitle>{t('mes.erp.runs')}</DialogTitle></DialogHeader>
                    <div className="max-h-96 overflow-y-auto">
                        <Table>
                            <TableBody>
                                {runs.map((r) => (
                                    <TableRow key={r.id}>
                                        <TableCell className="text-xs">{fmtTime(r.started_at)}</TableCell>
                                        <TableCell>{r.direction}</TableCell>
                                        <TableCell className="tabular-nums">+{r.created} ~{r.updated} ={r.skipped} !{r.errors}</TableCell>
                                        <TableCell className="text-xs text-muted-foreground">{r.detail}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </DialogContent>
            </Dialog>
            <Dialog open={!!edit} onOpenChange={(o) => !o && setEdit(null)}>
                <DialogContent className="max-h-[90vh] max-w-3xl overflow-y-auto">
                    <DialogHeader><DialogTitle>{edit?.id ? t('mes.erp.edit') : t('mes.erp.new')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="space-y-4">
                            <div className="grid gap-3 sm:grid-cols-3">
                                <Field label={t('mes.erp.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                                <Field label={t('mes.erp.kind')}>
                                    <NativeSelect value={edit.kind} onChange={(e) => setEdit({ ...edit, kind: e.target.value as 'rest' | 'csv' })}>
                                        <option value="csv">CSV</option>
                                        <option value="rest">REST (JSON)</option>
                                    </NativeSelect>
                                </Field>
                                <Field label={t('mes.erp.interval')}><Input type="number" min={0} value={edit.interval_s ?? 0} onChange={(e) => setEdit({ ...edit, interval_s: Number(e.target.value) })} /></Field>
                            </div>
                            {edit.kind === 'rest' ? (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <Field label={t('mes.erp.pull_url')}><Input value={cfg.pull_url ?? ''} onChange={(e) => setCfg({ pull_url: e.target.value })} placeholder="https://erp.example.com/api/orders" /></Field>
                                    <Field label={t('mes.erp.items_path')}><Input value={cfg.items_path ?? ''} onChange={(e) => setCfg({ items_path: e.target.value })} placeholder="d.results" /></Field>
                                    <Field label={t('mes.erp.push_url')}><Input value={cfg.push_url ?? ''} onChange={(e) => setCfg({ push_url: e.target.value })} /></Field>
                                    <Field label={t('mes.erp.auth_header')}><Input value={cfg.auth_header ?? ''} onChange={(e) => setCfg({ auth_header: e.target.value })} placeholder="Authorization" /></Field>
                                    <Field label={t('mes.erp.secret')}><Input type="password" autoComplete="new-password" value={edit.secret ?? ''} placeholder={edit.has_secret ? '••••••••' : ''} onChange={(e) => setEdit({ ...edit, secret: e.target.value })} /></Field>
                                </div>
                            ) : (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <Field label={t('mes.erp.delimiter')}>
                                        <NativeSelect value={cfg.delimiter ?? ';'} onChange={(e) => setCfg({ delimiter: e.target.value })}>
                                            <option value=";">;</option><option value=",">,</option><option value="tab">tab</option><option value="|">|</option>
                                        </NativeSelect>
                                    </Field>
                                    <p className="text-xs text-muted-foreground">{t('mes.erp.dir_hint', { dir: `${fields?.directory ?? ''}/{org}/{id}/in|out` })}</p>
                                </div>
                            )}
                            <div className="grid gap-3 sm:grid-cols-3">
                                <Field label={t('mes.erp.date_layout')}><Input value={cfg.date_layout ?? ''} onChange={(e) => setCfg({ date_layout: e.target.value })} placeholder="2006-01-02 15:04" /></Field>
                                <Field label={t('mes.erp.confirm_on')}>
                                    <NativeSelect value={cfg.confirm_on ?? 'closed'} onChange={(e) => setCfg({ confirm_on: e.target.value as 'closed' | 'completed' })}>
                                        <option value="closed">{t('mes.status.closed')}</option>
                                        <option value="completed">{t('mes.status.completed')}</option>
                                    </NativeSelect>
                                </Field>
                                <label className="flex items-center gap-2 pt-6 text-sm"><Switch checked={!!cfg.release_on_import} onCheckedChange={(v) => setCfg({ release_on_import: v })} /> {t('mes.erp.release_on_import')}</label>
                            </div>
                            <div className="grid gap-4 md:grid-cols-2">
                                {(['orders', 'confirmations'] as const).map((side) => (
                                    <div key={side} className="space-y-2">
                                        <h4 className="font-semibold">{t(`mes.erp.mapping_${side}`)}</h4>
                                        {(fields?.[side] ?? []).map((f) => (
                                            <div key={f} className="grid grid-cols-2 items-center gap-2">
                                                <span className="font-mono text-xs">{f}</span>
                                                <Input className="h-8" placeholder={f} value={mapping(side, f)} onChange={(e) => setMapping(side, f, e.target.value)} />
                                            </div>
                                        ))}
                                        {(fields?.custom_orders ?? []).length > 0 && (
                                            <>
                                                <p className="pt-2 text-xs font-medium text-muted-foreground">{t('customFields.erp_title')}</p>
                                                {(fields?.custom_orders ?? []).map((f) => (
                                                    <div key={f.field} className="grid grid-cols-2 items-center gap-2">
                                                        <span className="min-w-0 text-xs"><span className="block truncate">{f.label}</span><span className="block truncate font-mono text-muted-foreground">{f.field}</span></span>
                                                        <Input className="h-8" placeholder={side === 'orders' ? t('customFields.erp_ph_in') : t('customFields.erp_ph_out')}
                                                            aria-label={`${f.label} — ${t(`mes.erp.mapping_${side}`)}`}
                                                            value={mapping(side, f.field)} onChange={(e) => setMapping(side, f.field, e.target.value)} />
                                                    </div>
                                                ))}
                                                {side === 'orders' && <p className="text-xs text-muted-foreground">{t('customFields.erp_hint')}</p>}
                                            </>
                                        )}
                                    </div>
                                ))}
                            </div>
                            <label className="flex items-center gap-2 text-sm"><Switch checked={edit.enabled !== false} onCheckedChange={(v) => setEdit({ ...edit, enabled: v })} /> {t('mes.active')}</label>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!edit?.name || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default ErpConnectorsPage;
