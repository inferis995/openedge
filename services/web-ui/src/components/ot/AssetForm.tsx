// Everything of an asset a person can correct, in one form
// (docs/modules/OT_ASSETS.md): only what changed is sent, and becomes theirs.
import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { otApi, type AssetInput, type OtAsset } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { ROLES } from '@/lib/otAssets';

type TextField = 'name' | 'vendor' | 'model' | 'product_family' | 'order_number' | 'firmware_version' | 'hardware_version' | 'serial' | 'cpe'
    | 'ip' | 'mac' | 'hostname' | 'line';

function Group({ title, children }: { title: string; children: ReactNode }) {
    return (
        <fieldset className="border-t pt-4 first:border-t-0 first:pt-0">
            <legend className="float-left mb-3 w-full text-base font-semibold">{title}</legend>
            <div className="clear-both grid gap-4 sm:grid-cols-2">{children}</div>
        </fieldset>
    );
}

export function AssetFormDialog({ org, asset, onClose }: { org: number; asset: OtAsset; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const opts = useQuery({ queryKey: ['ota', 'options', org], queryFn: () => otApi.options(org), staleTime: 60_000 });
    const [draft, setDraft] = useState<AssetInput>({});
    const save = useMutation({
        mutationFn: (body: AssetInput) => otApi.update(org, asset.id, body),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['ota'] }); showApiSuccess(t('common.saved')); onClose(); },
        onError: (e) => showApiError(e, t('ota.save_failed')),
    });
    const val = <K extends keyof OtAsset>(k: K): OtAsset[K] => (k in draft ? (draft as OtAsset)[k] : asset[k]);
    const set = (patch: AssetInput) => setDraft((d) => ({ ...d, ...patch }));
    const text = (f: TextField) => (
        <Field key={f} label={t(`ota.field.${f}`)} htmlFor={`ota-f-${f}`}>
            <Input id={`ota-f-${f}`} value={String(val(f) ?? '')} onChange={(e) => set({ [f]: e.target.value })} />
        </Field>
    );
    const pick = (f: string, label: string, value: number | string, onPick: (v: string) => void, options: { id: number | string; name: string }[], empty = true) => (
        <Field key={f} label={label} htmlFor={`ota-f-${f}`}>
            <NativeSelect id={`ota-f-${f}`} className="w-full" value={value} onChange={(e) => onPick(e.target.value)}>
                {empty && <option value={0}>–</option>}
                {options.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
            </NativeSelect>
        </Field>
    );
    const o = opts.data;
    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
                <DialogHeader><DialogTitle>{t('ota.edit')}</DialogTitle><DialogDescription>{t('ota.edit_help')}</DialogDescription></DialogHeader>
                <form className="grid gap-5" onSubmit={(e) => { e.preventDefault(); if (Object.keys(draft).length > 0) save.mutate(draft); }}>
                    <Group title={t('ota.identity')}>
                        {text('name')}
                        {pick('role', t('ota.field.role'), String(val('role') ?? ''), (role) => set({ role }), ROLES.map((r) => ({ id: r, name: t(`ota.role.${r}`) })), false)}
                        {(['vendor', 'model', 'product_family', 'order_number', 'firmware_version', 'hardware_version', 'serial', 'cpe'] as const).map(text)}
                    </Group>
                    <Group title={t('ota.network')}>{(['ip', 'mac', 'hostname'] as const).map(text)}</Group>
                    <Group title={t('ota.context')}>
                        {pick('zone', t('ota.field.zone'), val('zone_id') ?? 0, (v) => set({ zone_id: Number(v) }), (o?.zones ?? []).map((z) => ({ id: z.id, name: `${z.name} (SL ${z.parent})` })))}
                        {pick('criticality', t('ota.field.criticality'), Number(val('criticality')), (v) => set({ criticality: Number(v) }), [1, 2, 3, 4, 5].map((n) => ({ id: n, name: t(`ota.crit.${n}`) })), false)}
                        {pick('lifecycle', t('ota.field.lifecycle'), String(val('lifecycle')), (v) => set({ lifecycle: v as OtAsset['lifecycle'] }), ['in_service', 'spare', 'decommissioned'].map((l) => ({ id: l, name: t(`ota.lifecycle.${l}`) })), false)}
                        <Field label={t('ota.field.end_of_support')} htmlFor="ota-f-eos"><Input id="ota-f-eos" type="date" value={String(val('end_of_support') ?? '')} onChange={(e) => set({ end_of_support: e.target.value })} /></Field>
                        {pick('site', t('common.site'), Number(val('site_id') ?? 0), (v) => set({ site_id: Number(v) || 0 }), o?.sites ?? [])}
                        {pick('area', t('common.area'), Number(val('area_id') ?? 0), (v) => set({ area_id: Number(v) || 0 }), (o?.areas ?? []).filter((x) => !val('site_id') || x.parent === val('site_id')))}
                        {text('line')}
                        {pick('owner', t('ota.field.owner'), Number(val('owner_id') ?? 0), (v) => set({ owner_id: Number(v) }), o?.people ?? [])}
                    </Group>
                    <Group title={t('ota.links')}>
                        {pick('gateway_id', t('ota.field.gateway_id'), Number(val('gateway_id') ?? 0), (v) => set({ gateway_id: Number(v) }), o?.gateways ?? [])}
                        {pick('cmms_asset_id', t('ota.field.cmms_asset_id'), Number(val('cmms_asset_id') ?? 0), (v) => set({ cmms_asset_id: Number(v) }), o?.cmms_assets ?? [])}
                        {pick('machine_id', t('ota.field.machine_id'), Number(val('machine_id') ?? 0), (v) => set({ machine_id: Number(v) }), o?.machines ?? [])}
                        <Field label={t('ota.field.notes')} htmlFor="ota-notes" className="sm:col-span-2"><Textarea id="ota-notes" value={String(val('notes') ?? '')} onChange={(e) => set({ notes: e.target.value })} /></Field>
                    </Group>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={Object.keys(draft).length === 0 || save.isPending}>{t('common.save')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
