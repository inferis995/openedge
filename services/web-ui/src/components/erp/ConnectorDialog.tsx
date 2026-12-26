import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { mesApi, type Connector, type ConnectorConfig, type ConnectorKind } from '@/api/mes';
import { Field, FieldGroup } from '@/components/mes/common';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { FormError, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { KIND_LABELS } from './kinds';

type Side = 'orders' | 'confirmations';
type Params = Record<string, string>;

const isObject = (v: unknown): v is ConnectorConfig => typeof v === 'object' && v !== null && !Array.isArray(v);

/** A connector to the ERP: how to reach it, what to do with its orders, which field is which. */
export function ConnectorDialog({ initial, onClose }: { initial: Partial<Connector>; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: fields } = useQuery({ queryKey: ['mes-erp-fields'], queryFn: mesApi.erpFields });
    const { data: presets = [] } = useQuery({ queryKey: ['mes-erp-presets'], queryFn: mesApi.erpPresets, staleTime: 3_600_000 });
    const [edit, setEdit] = useState<Partial<Connector>>(initial);
    const [showJson, setShowJson] = useState(false);
    // What is being typed in the JSON box; null: the box shows the configuration as it is.
    const [json, setJson] = useState<string | null>(null);
    const [jsonBad, setJsonBad] = useState(false);

    const save = useMutation({
        mutationFn: () => mesApi.saveConnector(edit),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['mes-erp'] }); onClose(); },
        onError: (e) => showApiError(e, t('mes.erp.save_failed')),
    });
    const submit = (e: FormEvent) => {
        e.preventDefault();
        if (edit.name && !jsonBad) save.mutate();
    };

    const cfg = edit.config ?? {};
    const setCfg = (p: Partial<ConnectorConfig>) => {
        setJson(null);
        setJsonBad(false);
        setEdit({ ...edit, config: { ...cfg, ...p } });
    };
    const typeJson = (text: string) => {
        setJson(text);
        try {
            const parsed: unknown = JSON.parse(text);
            setJsonBad(!isObject(parsed));
            if (isObject(parsed)) setEdit({ ...edit, config: parsed });
        } catch {
            setJsonBad(true);
        }
    };
    const mapping = (side: Side, field: string) => edit.mapping?.[side]?.[field] ?? '';
    const setMapping = (side: Side, field: string, v: string) => {
        // The other sections (the routing's operations) stay as they are.
        const m = { ...(edit.mapping ?? {}), orders: { ...(edit.mapping?.orders ?? {}) }, confirmations: { ...(edit.mapping?.confirmations ?? {}) } };
        if (v) m[side][field] = v; else delete m[side][field];
        setEdit({ ...edit, mapping: m });
    };
    const dyn = cfg.dynamics ?? {};
    const setDyn = (p: Partial<NonNullable<ConnectorConfig['dynamics']>>) => setCfg({ dynamics: { ...dyn, ...p } });
    const odoo = cfg.odoo ?? {};
    const setOdoo = (p: Partial<NonNullable<ConnectorConfig['odoo']>>) => setCfg({ odoo: { ...odoo, ...p } });
    const sap = (cfg.sap ?? {}) as Params;
    const setSap = (p: Params) => setCfg({ sap: { ...sap, ...p } });
    const oauth = cfg.oauth2 ?? {};
    const preset = presets.find((p) => p.id === cfg.preset);
    const central = (dyn.variant ?? 'business_central') === 'business_central';

    const text = (label: string, value: string | undefined, set: (v: string) => void, placeholder?: string, className?: string) => (
        <Field label={label} className={className}><Input value={value ?? ''} placeholder={placeholder} onChange={(e) => set(e.target.value)} /></Field>
    );
    const secret = (label: string) => (
        <Field label={label} hint={edit.has_secret ? t('mes.erp.secret_keep') : undefined}>
            <PasswordInput autoComplete="new-password" value={edit.secret ?? ''} onChange={(e) => setEdit({ ...edit, secret: e.target.value })} />
        </Field>
    );
    const secret2 = (
        <Field label={t('mes.erp.secret2')} hint={edit.has_secret2 ? t('mes.erp.secret_keep') : undefined}>
            <PasswordInput autoComplete="new-password" value={edit.secret2 ?? ''} onChange={(e) => setEdit({ ...edit, secret2: e.target.value })} />
        </Field>
    );
    const toggle = (label: string, on: boolean, set: (v: boolean) => void) => (
        <label className="flex items-center gap-3 text-sm sm:col-span-2"><Switch checked={on} onCheckedChange={set} /> {label}</label>
    );

    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-h-[90dvh] max-w-3xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{edit.id ? t('mes.erp.edit') : t('mes.erp.new')}</DialogTitle>
                    <DialogDescription>{t('mes.erp.form_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-6" onSubmit={submit}>
                    <FieldGroup title={t('mes.erp.group_general')}>
                        {text(t('mes.erp.name'), edit.name, (v) => setEdit({ ...edit, name: v }))}
                        <Field label={t('mes.erp.kind')}>
                            <NativeSelect className="w-full" value={edit.kind} onChange={(e) => {
                                setJson(null);
                                setJsonBad(false);
                                setEdit({ ...edit, kind: e.target.value as ConnectorKind, config: { ...cfg, preset: undefined } });
                            }}>
                                {(Object.keys(KIND_LABELS) as ConnectorKind[]).map((k) => <option key={k} value={k}>{KIND_LABELS[k]}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('mes.erp.interval')} hint={t('mes.erp.interval_hint')}>
                            <Input type="number" min={0} value={edit.interval_s ?? 0} onChange={(e) => setEdit({ ...edit, interval_s: Number(e.target.value) })} />
                        </Field>
                        {toggle(t('mes.erp.enabled'), edit.enabled !== false, (v) => setEdit({ ...edit, enabled: v }))}
                    </FieldGroup>

                    <FieldGroup title={t('mes.erp.group_connection')}>
                        {!edit.id && (edit.kind === 'rest' || edit.kind === 'csv') && (
                            <Field label={t('mes.erp.preset')} className="sm:col-span-2"
                                hint={preset ? t(preset.secret2 ? 'mes.erp.preset_hint2' : 'mes.erp.preset_hint', { secret: preset.secret, secret2: preset.secret2 }) : undefined}>
                                <NativeSelect className="w-full" value={cfg.preset ?? ''} onChange={(e) => {
                                    const p = presets.find((x) => x.id === e.target.value);
                                    setEdit({ ...edit, kind: p?.kind ?? edit.kind, preset_params: {}, config: { ...cfg, preset: p?.id } });
                                }}>
                                    <option value="">{t('mes.erp.no_preset')}</option>
                                    {presets.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
                                </NativeSelect>
                            </Field>
                        )}
                        {!edit.id && preset && (preset.params ?? []).map((k) => (
                            <Field key={k} label={<span className="font-mono">{k}</span>}>
                                <Input value={edit.preset_params?.[k] ?? ''} onChange={(e) => setEdit({ ...edit, preset_params: { ...(edit.preset_params ?? {}), [k]: e.target.value } })} />
                            </Field>
                        ))}
                        {edit.kind === 'rest' && preset && <>{secret(t('mes.erp.secret'))}{preset.secret2 && secret2}</>}
                        {edit.kind === 'rest' && !preset && (
                            <>
                                {text(t('mes.erp.pull_url'), cfg.pull_url, (v) => setCfg({ pull_url: v }), 'https://erp.example.com/api/orders', 'sm:col-span-2')}
                                {text(t('mes.erp.push_url'), cfg.push_url, (v) => setCfg({ push_url: v }), 'https://erp.example.com/api/confirmations', 'sm:col-span-2')}
                                {text(t('erpx.form.reversal_url'), cfg.reversal_url, (v) => setCfg({ reversal_url: v }), 'https://erp.example.com/api/confirmations/{confirmation}/cancel', 'sm:col-span-2')}
                                {text(t('mes.erp.items_path'), cfg.items_path, (v) => setCfg({ items_path: v }), 'd.results')}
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
                                {(cfg.auth || 'token') === 'token' && text(t('mes.erp.auth_header'), cfg.auth_header, (v) => setCfg({ auth_header: v }), 'Authorization')}
                                {cfg.auth === 'basic' && text(t('mes.erp.username'), cfg.username, (v) => setCfg({ username: v }))}
                                {cfg.auth === 'oauth2' && (
                                    <>
                                        {text('Token URL', oauth.token_url, (v) => setCfg({ oauth2: { ...oauth, token_url: v } }), 'https://login.example.com/oauth2/token')}
                                        {text('Client ID', oauth.client_id, (v) => setCfg({ oauth2: { ...oauth, client_id: v } }))}
                                        {text('Scope', oauth.scope, (v) => setCfg({ oauth2: { ...oauth, scope: v } }))}
                                    </>
                                )}
                                {secret(cfg.auth === 'oauth2' ? t('mes.erp.client_secret') : cfg.auth === 'basic' ? t('mes.erp.password') : t('mes.erp.secret'))}
                                {text(t('mes.erp.api_key_header'), cfg.api_key_header, (v) => setCfg({ api_key_header: v }), 'x-api-key')}
                                {secret2}
                            </>
                        )}
                        {edit.kind === 'csv' && (
                            <Field label={t('mes.erp.delimiter')} className="sm:col-span-2"
                                hint={<>{t('mes.erp.dir_hint')} <span className="break-all font-mono">{`${fields?.directory ?? ''}/{org}/{id}/in|out`}</span></>}>
                                <NativeSelect className="w-full sm:w-48" value={cfg.delimiter ?? ';'} onChange={(e) => setCfg({ delimiter: e.target.value })}>
                                    <option value=";">;</option><option value=",">,</option><option value="tab">tab</option><option value="|">|</option>
                                </NativeSelect>
                            </Field>
                        )}
                        {edit.kind === 'sap' && (
                            <>
                                {text(t('mes.erp.sap_orders'), sap.order_service_url, (v) => setSap({ order_service_url: v }), 'https://s4.example.com/sap/opu/odata/sap/API_PRODUCTION_ORDER_2_SRV', 'sm:col-span-2')}
                                {text(t('mes.erp.sap_confirmations'), sap.confirmation_service_url, (v) => setSap({ confirmation_service_url: v }), 'https://s4.example.com/sap/opu/odata/sap/API_PROD_ORDER_CONFIRMATION_2_SRV', 'sm:col-span-2')}
                                {text(t('mes.erp.username'), sap.username, (v) => setSap({ username: v }))}
                                {secret(t('mes.erp.password'))}
                                {text('sap-client', sap.client, (v) => setSap({ client: v }), '100')}
                            </>
                        )}
                        {edit.kind === 'dynamics' && (
                            <>
                                <Field label={t('mes.erp.dyn_variant')}>
                                    <NativeSelect className="w-full" value={dyn.variant ?? 'business_central'} onChange={(e) => setDyn({ variant: e.target.value as 'business_central' | 'finance_operations' })}>
                                        <option value="business_central">Business Central</option>
                                        <option value="finance_operations">Finance and Operations (Supply Chain)</option>
                                    </NativeSelect>
                                </Field>
                                {text(t('mes.erp.dyn_tenant'), dyn.tenant_id, (v) => setDyn({ tenant_id: v }), 'contoso.onmicrosoft.com')}
                                {text(t('mes.erp.dyn_client_id'), dyn.client_id, (v) => setDyn({ client_id: v }))}
                                {secret(t('mes.erp.client_secret'))}
                                {central ? (
                                    <>
                                        {text(t('mes.erp.dyn_environment'), dyn.environment, (v) => setDyn({ environment: v }), 'production')}
                                        {text(t('mes.erp.dyn_company'), dyn.company_id, (v) => setDyn({ company_id: v }))}
                                        {text(t('mes.erp.dyn_api_path'), dyn.api_path, (v) => setDyn({ api_path: v }), 'api/microsoft/analytics/v1.0')}
                                        {text(t('mes.erp.dyn_conf_api_path'), dyn.confirmation_api_path, (v) => setDyn({ confirmation_api_path: v }), 'api/contoso/mes/v1.0')}
                                    </>
                                ) : (
                                    <>
                                        {text(t('mes.erp.dyn_base_url'), dyn.base_url, (v) => setDyn({ base_url: v }), 'https://contoso.operations.dynamics.com')}
                                        {text('dataAreaId', dyn.data_area_id, (v) => setDyn({ data_area_id: v }), 'usmf')}
                                        {toggle('cross-company', !!dyn.cross_company, (v) => setDyn({ cross_company: v }))}
                                    </>
                                )}
                                {text(t('mes.erp.dyn_orders_entity'), dyn.orders_entity, (v) => setDyn({ orders_entity: v }), central ? 'manufacturingProductionOrders' : 'ProductionOrderHeaders')}
                                {text(t('mes.erp.dyn_orders_query'), dyn.orders_query, (v) => setDyn({ orders_query: v }), "$filter=status eq 'Released'")}
                                {text(t('mes.erp.dyn_conf_entity'), dyn.confirmation_entity, (v) => setDyn({ confirmation_entity: v }))}
                            </>
                        )}
                        {edit.kind === 'odoo' && (
                            <>
                                {text('URL', odoo.url, (v) => setOdoo({ url: v }), 'https://acme.odoo.com')}
                                {text(t('mes.erp.odoo_database'), odoo.database, (v) => setOdoo({ database: v }))}
                                {text(t('mes.erp.odoo_login'), odoo.login, (v) => setOdoo({ login: v }))}
                                {secret(t('mes.erp.odoo_key'))}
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
                                {text(t('mes.erp.odoo_model'), odoo.confirm_model, (v) => setOdoo({ confirm_model: v }), 'mrp.production')}
                                {text(t('mes.erp.odoo_domain'), odoo.domain, (v) => setOdoo({ domain: v }), '[["state","in",["confirmed","progress"]]]')}
                            </>
                        )}
                    </FieldGroup>

                    <FieldGroup title={t('mes.erp.group_orders')}>
                        <Field label={t('mes.erp.confirm_on')}>
                            <NativeSelect className="w-full" value={cfg.confirm_on ?? 'closed'} onChange={(e) => setCfg({ confirm_on: e.target.value as 'closed' | 'completed' })}>
                                <option value="closed">{t('mes.erp.confirm_closed')}</option>
                                <option value="completed">{t('mes.erp.confirm_completed')}</option>
                            </NativeSelect>
                        </Field>
                        <Field label={t('mes.erp.date_layout')} hint={t('mes.erp.date_layout_hint')}>
                            <Input value={cfg.date_layout ?? ''} onChange={(e) => setCfg({ date_layout: e.target.value })} placeholder="2006-01-02 15:04" />
                        </Field>
                        {edit.kind !== 'odoo' && edit.kind !== 'sap' && (
                            <Field label={t('erpx.form.quantities')} hint={t('erpx.form.quantities_hint')}>
                                <NativeSelect className="w-full" value={cfg.confirm_quantities || 'difference'} onChange={(e) => setCfg({ confirm_quantities: e.target.value as 'difference' | 'total' })}>
                                    <option value="difference">{t('erpx.form.difference')}</option>
                                    <option value="total">{t('erpx.form.total')}</option>
                                </NativeSelect>
                            </Field>
                        )}
                        {toggle(t('erpx.form.partial'), !!cfg.partial_confirmations, (v) => setCfg({ partial_confirmations: v }))}
                        {toggle(t('mes.erp.release_on_import'), !!cfg.release_on_import, (v) => setCfg({ release_on_import: v }))}
                    </FieldGroup>

                    <FieldGroup title={t('mes.erp.group_mapping')} hint={t('mes.erp.mapping_hint')} className="gap-x-8 gap-y-6">
                        {(['orders', 'confirmations'] as const).map((side) => (
                            <div key={side} role="group" aria-label={t(`mes.erp.mapping_${side}`)} className="min-w-0 space-y-2">
                                <p className="text-sm font-medium">{t(`mes.erp.mapping_${side}`)}</p>
                                {(fields?.[side] ?? []).map((f) => (
                                    <label key={f} className="grid grid-cols-[8rem_minmax(0,1fr)] items-center gap-2">
                                        <span className="break-all font-mono text-xs">{f}</span>
                                        <Input placeholder={f} value={mapping(side, f)} onChange={(e) => setMapping(side, f, e.target.value)} />
                                    </label>
                                ))}
                                {(fields?.custom_orders ?? []).length > 0 && (
                                    <>
                                        <p className="pt-2 text-sm font-medium">{t('customFields.erp_title')}</p>
                                        {(fields?.custom_orders ?? []).map((f) => (
                                            <div key={f.field} className="grid grid-cols-[8rem_minmax(0,1fr)] items-center gap-2">
                                                <span className="min-w-0 text-sm"><span className="block break-words">{f.label}</span><span className="block break-all font-mono text-xs text-muted-foreground">{f.field}</span></span>
                                                <Input placeholder={side === 'orders' ? t('customFields.erp_ph_in') : t('customFields.erp_ph_out')}
                                                    aria-label={`${f.label}, ${t(`mes.erp.mapping_${side}`)}`}
                                                    value={mapping(side, f.field)} onChange={(e) => setMapping(side, f.field, e.target.value)} />
                                            </div>
                                        ))}
                                        {side === 'orders' && <p className="text-xs text-muted-foreground">{t('customFields.erp_hint')}</p>}
                                    </>
                                )}
                            </div>
                        ))}
                    </FieldGroup>

                    {edit.id && (
                        <div className="space-y-2 border-t pt-4">
                            <Button type="button" variant="outline" size="sm" aria-expanded={showJson} onClick={() => setShowJson(!showJson)}>{t('mes.erp.advanced')}</Button>
                            {showJson && (
                                <>
                                    <Textarea className="h-64 font-mono text-xs" aria-label={t('mes.erp.advanced')} aria-invalid={jsonBad}
                                        value={json ?? JSON.stringify(cfg, null, 2)} onChange={(e) => typeJson(e.target.value)} />
                                    <FormError>{jsonBad && t('mes.erp.advanced_bad')}</FormError>
                                </>
                            )}
                        </div>
                    )}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!edit.name || jsonBad || save.isPending}>{t('common.save')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
