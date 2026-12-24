import { useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeftRight, Plus, Pencil, Trash2, Play, Upload, Download } from '@/components/icons';

import { mesApi, type Connector, type ConnectorKind } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { confirmAction } from '@/lib/confirm';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { fmtTime } from '@/lib/mesFormat';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';

const ErpConnectorsPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data: list = [] } = useQuery({ queryKey: ['mes-erp'], queryFn: mesApi.connectors, refetchInterval: 30_000 });
    const { data: fields } = useQuery({ queryKey: ['mes-erp-fields'], queryFn: mesApi.erpFields });
    const { data: presets = [] } = useQuery({ queryKey: ['mes-erp-presets'], queryFn: mesApi.erpPresets, staleTime: 3_600_000 });
    const [advanced, setAdvanced] = useState<string | null>(null);
    const [edit, setEdit] = useState<Partial<Connector> | null>(null);
    const [runsOf, setRunsOf] = useState<number | null>(null);
    const fileRef = useRef<HTMLInputElement>(null);
    const [importTo, setImportTo] = useState<number | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-erp'] });
    const { data: runs = [] } = useQuery({ queryKey: ['mes-erp-runs', runsOf], queryFn: () => mesApi.runs(runsOf!), enabled: runsOf !== null });

    const save = useMutation({
        mutationFn: () => mesApi.saveConnector(edit!),
        onSuccess: () => { refresh(); setEdit(null); setAdvanced(null); },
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
    const dyn = cfg.dynamics ?? {};
    const setDyn = (p: Partial<NonNullable<Connector['config']['dynamics']>>) => setCfg({ dynamics: { ...dyn, ...p } });
    const odoo = cfg.odoo ?? {};
    const setOdoo = (p: Partial<NonNullable<Connector['config']['odoo']>>) => setCfg({ odoo: { ...odoo, ...p } });
    const sap = (cfg.sap ?? {}) as Record<string, string>;
    const setSap = (p: Record<string, string>) => setCfg({ sap: { ...sap, ...p } });
    const oauth = cfg.oauth2 ?? {};
    const preset = presets.find((p) => p.id === cfg.preset);
    const setParam = (k: string, v: string) => setEdit({ ...edit, preset_params: { ...(edit?.preset_params ?? {}), [k]: v } });
    const secretField = (label: string) => (
        <Field label={label}><Input type="password" autoComplete="new-password" value={edit?.secret ?? ''} placeholder={edit?.has_secret ? '••••••••' : ''} onChange={(e) => setEdit({ ...edit, secret: e.target.value })} /></Field>
    );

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
                action={isAdmin() ? <Button size="sm" className="gap-2" onClick={() => setEdit({ kind: 'csv', enabled: true, interval_s: 0, config: { delimiter: ';', confirm_on: 'closed' }, mapping: { orders: {}, confirmations: {} } })}><Plus size={16} /> {t('mes.erp.new')}</Button> : undefined} /> : (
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
                                                <Button size="icon" variant="ghost" title={t('mes.erp.run_now')} onClick={() => run.mutate(c.id)}><Play size={16} /></Button>
                                                <Button size="icon" variant="ghost" title={t('mes.erp.import_csv')} onClick={() => { setImportTo(c.id); fileRef.current?.click(); }}><Upload size={16} /></Button>
                                                <Button size="icon" variant="ghost" title={t('mes.erp.export_csv')} onClick={() => exportCSV(c, true)}><Download size={16} /></Button>
                                                <Button size="icon" variant="ghost" title={t('common.edit')} onClick={() => setEdit({ ...c, secret: undefined })}><Pencil size={16} /></Button>
                                                <Button size="icon" variant="ghost" title={t('common.delete')} onClick={async () => {
                                                    if (await confirmAction({ title: t('mes.erp.delete_confirm', { name: c.name }), destructive: true })) del.mutate(c.id);
                                                }}><Trash2 size={16} /></Button>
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
            <Dialog open={!!edit} onOpenChange={(o) => { if (!o) { setEdit(null); setAdvanced(null); } }}>
                <DialogContent className="max-h-[90vh] max-w-3xl overflow-y-auto">
                    <DialogHeader><DialogTitle>{edit?.id ? t('mes.erp.edit') : t('mes.erp.new')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="space-y-4">
                            <div className="grid gap-3 sm:grid-cols-3">
                                <Field label={t('mes.erp.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                                <Field label={t('mes.erp.kind')}>
                                    <NativeSelect className="w-full" value={edit.kind} onChange={(e) => setEdit({ ...edit, kind: e.target.value as ConnectorKind, config: { ...cfg, preset: undefined } })}>
                                        <option value="csv">CSV</option>
                                        <option value="rest">REST (JSON)</option>
                                        <option value="sap">SAP S/4HANA (OData)</option>
                                        <option value="dynamics">Microsoft Dynamics 365</option>
                                        <option value="odoo">Odoo (JSON-RPC)</option>
                                    </NativeSelect>
                                </Field>
                                <Field label={t('mes.erp.interval')}><Input type="number" min={0} value={edit.interval_s ?? 0} onChange={(e) => setEdit({ ...edit, interval_s: Number(e.target.value) })} /></Field>
                            </div>
                            {!edit.id && (edit.kind === 'rest' || edit.kind === 'csv') && (
                                <div className="space-y-2 rounded-md border p-3">
                                    <Field label={t('mes.erp.preset')}>
                                        <NativeSelect className="w-full" value={cfg.preset ?? ''} onChange={(e) => {
                                            const p = presets.find((x) => x.id === e.target.value);
                                            setEdit({ ...edit, kind: p?.kind ?? edit.kind, preset_params: {}, config: { ...cfg, preset: p?.id } });
                                        }}>
                                            <option value="">{t('mes.erp.no_preset')}</option>
                                            {presets.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
                                        </NativeSelect>
                                    </Field>
                                    {preset && (
                                        <>
                                            <div className="grid gap-3 sm:grid-cols-2">
                                                {(preset.params ?? []).map((k) => (
                                                    <Field key={k} label={k}><Input value={edit.preset_params?.[k] ?? ''} onChange={(e) => setParam(k, e.target.value)} /></Field>
                                                ))}
                                            </div>
                                            <p className="text-xs text-muted-foreground">{t('mes.erp.preset_hint', { secret: preset.secret, secret2: preset.secret2 ?? '—' })}</p>
                                        </>
                                    )}
                                </div>
                            )}
                            {edit.kind === 'rest' && !preset && (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <Field label={t('mes.erp.pull_url')}><Input value={cfg.pull_url ?? ''} onChange={(e) => setCfg({ pull_url: e.target.value })} placeholder="https://erp.example.com/api/orders" /></Field>
                                    <Field label={t('mes.erp.items_path')}><Input value={cfg.items_path ?? ''} onChange={(e) => setCfg({ items_path: e.target.value })} placeholder="d.results" /></Field>
                                    <Field label={t('mes.erp.push_url')}><Input value={cfg.push_url ?? ''} onChange={(e) => setCfg({ push_url: e.target.value })} /></Field>
                                    <Field label={t('mes.erp.paging')}>
                                        <NativeSelect className="w-full" value={cfg.paging?.mode ?? 'none'} onChange={(e) => setCfg({ paging: e.target.value === 'none' ? undefined : { ...(cfg.paging ?? {}), mode: e.target.value as 'next_link' | 'offset' | 'page' } })}>
                                            <option value="none">{t('mes.erp.paging_none')}</option>
                                            <option value="next_link">next link (@odata.nextLink, links[rel=next])</option>
                                            <option value="offset">offset / limit</option>
                                            <option value="page">page</option>
                                        </NativeSelect>
                                    </Field>
                                    <Field label={t('mes.erp.auth')}>
                                        <NativeSelect className="w-full" value={cfg.auth || 'token'} onChange={(e) => setCfg({ auth: e.target.value as 'token' | 'basic' | 'oauth2' | 'none' })}>
                                            <option value="token">{t('mes.erp.auth_token')}</option>
                                            <option value="basic">Basic</option>
                                            <option value="oauth2">OAuth2 (client credentials)</option>
                                            <option value="none">{t('mes.erp.auth_none')}</option>
                                        </NativeSelect>
                                    </Field>
                                    {(cfg.auth || 'token') === 'token' && <Field label={t('mes.erp.auth_header')}><Input value={cfg.auth_header ?? ''} onChange={(e) => setCfg({ auth_header: e.target.value })} placeholder="Authorization" /></Field>}
                                    {cfg.auth === 'basic' && <Field label={t('mes.erp.username')}><Input value={cfg.username ?? ''} onChange={(e) => setCfg({ username: e.target.value })} /></Field>}
                                    {cfg.auth === 'oauth2' && (
                                        <>
                                            <Field label="Token URL"><Input value={oauth.token_url ?? ''} onChange={(e) => setCfg({ oauth2: { ...oauth, token_url: e.target.value } })} placeholder="https://login.example.com/oauth2/token" /></Field>
                                            <Field label="Client ID"><Input value={oauth.client_id ?? ''} onChange={(e) => setCfg({ oauth2: { ...oauth, client_id: e.target.value } })} /></Field>
                                            <Field label="Scope"><Input value={oauth.scope ?? ''} onChange={(e) => setCfg({ oauth2: { ...oauth, scope: e.target.value } })} /></Field>
                                        </>
                                    )}
                                    {secretField(cfg.auth === 'oauth2' ? t('mes.erp.client_secret') : cfg.auth === 'basic' ? t('mes.erp.password') : t('mes.erp.secret'))}
                                    <Field label={t('mes.erp.api_key_header')}><Input value={cfg.api_key_header ?? ''} onChange={(e) => setCfg({ api_key_header: e.target.value })} placeholder="x-api-key" /></Field>
                                    <Field label={t('mes.erp.secret2')}><Input type="password" autoComplete="new-password" value={edit.secret2 ?? ''} placeholder={edit.has_secret2 ? '••••••••' : ''} onChange={(e) => setEdit({ ...edit, secret2: e.target.value })} /></Field>
                                </div>
                            )}
                            {edit.kind === 'rest' && preset && (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    {secretField(t('mes.erp.secret'))}
                                    {preset.secret2 && <Field label={t('mes.erp.secret2')}><Input type="password" autoComplete="new-password" value={edit.secret2 ?? ''} onChange={(e) => setEdit({ ...edit, secret2: e.target.value })} /></Field>}
                                </div>
                            )}
                            {edit.kind === 'csv' && (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <Field label={t('mes.erp.delimiter')}>
                                        <NativeSelect className="w-full" value={cfg.delimiter ?? ';'} onChange={(e) => setCfg({ delimiter: e.target.value })}>
                                            <option value=";">;</option><option value=",">,</option><option value="tab">tab</option><option value="|">|</option>
                                        </NativeSelect>
                                    </Field>
                                    <p className="text-xs text-muted-foreground">{t('mes.erp.dir_hint', { dir: `${fields?.directory ?? ''}/{org}/{id}/in|out` })}</p>
                                </div>
                            )}
                            {edit.kind === 'sap' && (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <Field label={t('mes.erp.sap_orders')}><Input value={sap.order_service_url ?? ''} onChange={(e) => setSap({ order_service_url: e.target.value })} placeholder="https://s4.example.com/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV" /></Field>
                                    <Field label={t('mes.erp.sap_confirmations')}><Input value={sap.confirmation_service_url ?? ''} onChange={(e) => setSap({ confirmation_service_url: e.target.value })} placeholder="https://s4.example.com/sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV" /></Field>
                                    <Field label={t('mes.erp.username')}><Input value={sap.username ?? ''} onChange={(e) => setSap({ username: e.target.value })} /></Field>
                                    <Field label="sap-client"><Input value={sap.client ?? ''} onChange={(e) => setSap({ client: e.target.value })} placeholder="100" /></Field>
                                    {secretField(t('mes.erp.password'))}
                                </div>
                            )}
                            {edit.kind === 'dynamics' && (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <Field label={t('mes.erp.dyn_variant')}>
                                        <NativeSelect className="w-full" value={dyn.variant ?? 'business_central'} onChange={(e) => setDyn({ variant: e.target.value as 'business_central' | 'finance_operations' })}>
                                            <option value="business_central">Business Central</option>
                                            <option value="finance_operations">Finance and Operations (Supply Chain)</option>
                                        </NativeSelect>
                                    </Field>
                                    <Field label={t('mes.erp.dyn_tenant')}><Input value={dyn.tenant_id ?? ''} onChange={(e) => setDyn({ tenant_id: e.target.value })} placeholder="contoso.onmicrosoft.com" /></Field>
                                    <Field label={t('mes.erp.dyn_client_id')}><Input value={dyn.client_id ?? ''} onChange={(e) => setDyn({ client_id: e.target.value })} /></Field>
                                    {secretField(t('mes.erp.client_secret'))}
                                    {(dyn.variant ?? 'business_central') === 'business_central' ? (
                                        <>
                                            <Field label={t('mes.erp.dyn_environment')}><Input value={dyn.environment ?? ''} onChange={(e) => setDyn({ environment: e.target.value })} placeholder="production" /></Field>
                                            <Field label={t('mes.erp.dyn_company')}><Input value={dyn.company_id ?? ''} onChange={(e) => setDyn({ company_id: e.target.value })} /></Field>
                                            <Field label={t('mes.erp.dyn_api_path')}><Input value={dyn.api_path ?? ''} onChange={(e) => setDyn({ api_path: e.target.value })} placeholder="api/microsoft/analytics/v1.0" /></Field>
                                            <Field label={t('mes.erp.dyn_conf_api_path')}><Input value={dyn.confirmation_api_path ?? ''} onChange={(e) => setDyn({ confirmation_api_path: e.target.value })} placeholder="api/contoso/mes/v1.0" /></Field>
                                        </>
                                    ) : (
                                        <>
                                            <Field label={t('mes.erp.dyn_base_url')}><Input value={dyn.base_url ?? ''} onChange={(e) => setDyn({ base_url: e.target.value })} placeholder="https://contoso.operations.dynamics.com" /></Field>
                                            <Field label="dataAreaId"><Input value={dyn.data_area_id ?? ''} onChange={(e) => setDyn({ data_area_id: e.target.value })} placeholder="usmf" /></Field>
                                            <label className="flex items-center gap-2 pt-6 text-sm"><Switch checked={!!dyn.cross_company} onCheckedChange={(v) => setDyn({ cross_company: v })} /> cross-company</label>
                                        </>
                                    )}
                                    <Field label={t('mes.erp.dyn_orders_entity')}><Input value={dyn.orders_entity ?? ''} onChange={(e) => setDyn({ orders_entity: e.target.value })} placeholder={(dyn.variant ?? 'business_central') === 'business_central' ? 'manufacturingProductionOrders' : 'ProductionOrderHeaders'} /></Field>
                                    <Field label={t('mes.erp.dyn_orders_query')}><Input value={dyn.orders_query ?? ''} onChange={(e) => setDyn({ orders_query: e.target.value })} placeholder="$filter=status eq 'Released'" /></Field>
                                    <Field label={t('mes.erp.dyn_conf_entity')}><Input value={dyn.confirmation_entity ?? ''} onChange={(e) => setDyn({ confirmation_entity: e.target.value })} /></Field>
                                </div>
                            )}
                            {edit.kind === 'odoo' && (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <Field label="URL"><Input value={odoo.url ?? ''} onChange={(e) => setOdoo({ url: e.target.value })} placeholder="https://acme.odoo.com" /></Field>
                                    <Field label={t('mes.erp.odoo_database')}><Input value={odoo.database ?? ''} onChange={(e) => setOdoo({ database: e.target.value })} /></Field>
                                    <Field label={t('mes.erp.odoo_login')}><Input value={odoo.login ?? ''} onChange={(e) => setOdoo({ login: e.target.value })} /></Field>
                                    {secretField(t('mes.erp.odoo_key'))}
                                    <Field label={t('mes.erp.odoo_dates')}>
                                        <NativeSelect className="w-full" value={odoo.date_fields ?? 'auto'} onChange={(e) => setOdoo({ date_fields: e.target.value as 'auto' | 'v16' | 'v17' })}>
                                            <option value="auto">{t('mes.erp.odoo_dates_auto')}</option>
                                            <option value="v16">Odoo 16 (date_planned_start)</option>
                                            <option value="v17">Odoo 17+ (date_start)</option>
                                        </NativeSelect>
                                    </Field>
                                    <Field label={t('mes.erp.odoo_confirm')}>
                                        <NativeSelect className="w-full" value={odoo.confirm_method ?? 'write'} onChange={(e) => setOdoo({ confirm_method: e.target.value as 'write' | 'create' })}>
                                            <option value="write">write (qty_producing)</option>
                                            <option value="create">create</option>
                                        </NativeSelect>
                                    </Field>
                                    <Field label={t('mes.erp.odoo_model')}><Input value={odoo.confirm_model ?? ''} onChange={(e) => setOdoo({ confirm_model: e.target.value })} placeholder="mrp.production" /></Field>
                                    <Field label={t('mes.erp.odoo_domain')}><Input value={odoo.domain ?? ''} onChange={(e) => setOdoo({ domain: e.target.value })} placeholder='[["state","in",["confirmed","progress"]]]' /></Field>
                                </div>
                            )}
                            {edit.id && (
                                <div className="space-y-1">
                                    <button type="button" className="text-xs underline-offset-2 hover:underline" onClick={() => setAdvanced(advanced === null ? JSON.stringify(cfg, null, 2) : null)}>{t('mes.erp.advanced')}</button>
                                    {advanced !== null && (
                                        <Textarea className="h-64 font-mono text-xs" value={advanced} aria-label={t('mes.erp.advanced')} onChange={(e) => {
                                            setAdvanced(e.target.value);
                                            try { setEdit({ ...edit, config: JSON.parse(e.target.value) }); } catch { /* keep the last valid one */ }
                                        }} />
                                    )}
                                </div>
                            )}
                            <div className="grid gap-3 sm:grid-cols-3">
                                <Field label={t('mes.erp.date_layout')}><Input value={cfg.date_layout ?? ''} onChange={(e) => setCfg({ date_layout: e.target.value })} placeholder="2006-01-02 15:04" /></Field>
                                <Field label={t('mes.erp.confirm_on')}>
                                    <NativeSelect className="w-full" value={cfg.confirm_on ?? 'closed'} onChange={(e) => setCfg({ confirm_on: e.target.value as 'closed' | 'completed' })}>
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
