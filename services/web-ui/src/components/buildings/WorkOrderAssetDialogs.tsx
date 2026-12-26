// What an administrator fills in on the assets page: a new asset, a new
// maintenance plan.
import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { cmmsApi, fddApi, type CmmsAsset, type CmmsPlan } from '@/api/buildings';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import type { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { FieldGroup, MachineSelect, TagSelect } from '@/components/mes/common';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { useNavigationStore } from '@/stores/useNavigationStore';

type NewAsset = Parameters<typeof cmmsApi.saveAsset>[0];

export function AssetCreateDialog({ cf, saving, onSave, onClose }: {
    cf: ReturnType<typeof useCustomForm>;
    saving: boolean;
    onSave: (a: NewAsset) => void;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const units = useQuery({ queryKey: ['fdd-equipment', selectedOrgId], queryFn: fddApi.equipment, enabled: !!selectedOrgId, retry: false });
    const [code, setCode] = useState('');
    const [name, setName] = useState('');
    const [machine, setMachine] = useState<number | ''>('');
    const [unit, setUnit] = useState('');
    const [runTag, setRunTag] = useState<number | ''>('');
    const [tried, setTried] = useState(false);
    const submit = () => {
        setTried(true);
        if (!cf.validate() || !code || !name) return;
        onSave({ code, name, machine_id: machine || null, equipment_id: unit ? Number(unit) : null, run_hours_tag_id: runTag || null, custom: cf.payload() });
    };
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t('vx.cmms.add_asset')}</DialogTitle></DialogHeader>
                <div className="space-y-5">
                    <div className="grid gap-4 sm:grid-cols-[10rem_minmax(0,1fr)]">
                        <Field label={t('bld.cmms.code')} htmlFor="asset-code" error={tried && !code && t('vx.cmms.code_missing')}>
                            <Input id="asset-code" value={code} autoComplete="off" aria-invalid={tried && !code} onChange={(e) => setCode(e.target.value)} />
                        </Field>
                        <Field label={t('bld.name')} htmlFor="asset-name" error={tried && !name && t('vx.cmms.name_missing')}>
                            <Input id="asset-name" value={name} aria-invalid={tried && !name} onChange={(e) => setName(e.target.value)} />
                        </Field>
                    </div>
                    <div className="border-t pt-4">
                        <FieldGroup title={t('vx.cmms.asset_links')} hint={t('vx.cmms.asset_links_hint')}>
                            <Field label={t('bld.cmms.machine')} htmlFor="asset-machine"><MachineSelect id="asset-machine" value={machine} onChange={setMachine} /></Field>
                            <Field label={t('bld.cmms.hvac_unit')} htmlFor="asset-unit">
                                <NativeSelect id="asset-unit" className="w-full" value={unit} onChange={(e) => setUnit(e.target.value)}>
                                    <option value="">{t('vx.cmms.no_unit')}</option>
                                    {(units.data ?? []).map((u) => <option key={u.id} value={u.id}>{u.name}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('bld.cmms.run_hours_tag')} htmlFor="asset-tag" className="sm:col-span-2"><TagSelect id="asset-tag" value={runTag} onChange={setRunTag} /></Field>
                        </FieldGroup>
                    </div>
                    {cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="asset-cf" /></div>}
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={submit} disabled={saving}>{t('vx.cmms.add_asset_submit')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

const KINDS = ['calendar', 'run_hours', 'cycles'] as const;
const UNIT = { calendar: 'vx.cmms.unit_days', run_hours: 'vx.cmms.unit_hours', cycles: 'vx.cmms.unit_cycles' } as const;

export function PlanCreateDialog({ assets, saving, onSave, onClose }: {
    assets: CmmsAsset[]; saving: boolean; onSave: (p: Partial<CmmsPlan>) => void; onClose: () => void;
}) {
    const { t } = useTranslation();
    const [plan, setPlan] = useState<Partial<CmmsPlan>>({ kind: 'calendar', interval_days: 30, priority: 'medium', enabled: true, checklist: [] });
    const [tried, setTried] = useState(false);
    const calendar = plan.kind === 'calendar';
    const every = (calendar ? plan.interval_days : plan.interval_value) ?? '';
    const asset = assets.find((a) => a.id === plan.asset_id);
    // The server refuses a plan on a counter the asset does not have: said here, before sending.
    const noTag = asset && (plan.kind === 'run_hours' ? !asset.run_hours_tag_id : plan.kind === 'cycles' ? !asset.cycles_tag_id : false);
    const submit = () => {
        setTried(true);
        if (plan.asset_id && plan.title && every && !noTag) onSave(plan);
    };
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('vx.cmms.new_plan')}</DialogTitle>
                    <DialogDescription>{t('vx.cmms.plans_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('vx.cmms.plan_what')} htmlFor="plan-title" className="sm:col-span-2" error={tried && !plan.title && t('vx.cmms.plan_what_missing')}>
                        <Input id="plan-title" value={plan.title ?? ''} aria-invalid={tried && !plan.title} onChange={(e) => setPlan({ ...plan, title: e.target.value })} />
                    </Field>
                    <Field label={t('bld.cmms.asset')} htmlFor="plan-asset" className="sm:col-span-2" error={tried && !plan.asset_id && t('vx.cmms.plan_asset_missing')}>
                        <NativeSelect id="plan-asset" className="w-full" value={plan.asset_id ?? ''} aria-invalid={tried && !plan.asset_id}
                            onChange={(e) => setPlan({ ...plan, asset_id: Number(e.target.value) || undefined })}>
                            <option value="">{t('vx.cmms.pick_asset')}</option>
                            {assets.map((a) => <option key={a.id} value={a.id}>{a.name} ({a.code})</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('bld.cmms.plan_kind')} className="sm:col-span-2"
                        error={noTag && t(plan.kind === 'cycles' ? 'vx.cmms.no_cycles_tag' : 'vx.cmms.no_hours_tag')}
                        hint={calendar ? undefined : t(plan.kind === 'cycles' ? 'vx.cmms.cycles_hint' : 'vx.cmms.run_hours_hint')}>
                        <Segmented label={t('bld.cmms.plan_kind')} value={plan.kind ?? 'calendar'} onValueChange={(kind) => setPlan({ ...plan, kind })} className="w-full"
                            options={KINDS.map((k) => ({ value: k, label: t(`bld.cmms.kind.${k}`) }))} />
                    </Field>
                    <Field label={t('vx.cmms.plan_every')} htmlFor="plan-every" error={tried && !every && t('vx.cmms.plan_every_missing')}>
                        <div className="flex items-center gap-2">
                            <Input id="plan-every" type="number" min="1" inputMode="numeric" className="w-32 text-right" value={every} aria-invalid={tried && !every}
                                onChange={(e) => setPlan(calendar ? { ...plan, interval_days: Number(e.target.value) } : { ...plan, interval_value: Number(e.target.value) })} />
                            <span className="text-sm text-muted-foreground">{t(UNIT[plan.kind ?? 'calendar'])}</span>
                        </div>
                    </Field>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={submit} disabled={saving}>{t('vx.cmms.add_plan')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
