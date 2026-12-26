import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { cmmsApi, type WOPriority } from '@/api/buildings';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { FieldGroup } from '@/components/mes/common';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { apiError, PRIORITY_ORDER } from '@/lib/buildings';
import { endOfDay } from './workOrderDue';

/** A work order written by hand. Once created, the page opens it. */
export default function WorkOrderCreateDialog({ onClose }: { onClose: (id?: number) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const assets = useQuery({ queryKey: ['cmms-assets'], queryFn: () => cmmsApi.assets() });
    const [title, setTitle] = useState('');
    const [description, setDescription] = useState('');
    const [asset, setAsset] = useState('');
    const [priority, setPriority] = useState<WOPriority>('medium');
    const [assignee, setAssignee] = useState('');
    const [due, setDue] = useState('');
    const [steps, setSteps] = useState('');
    const [tried, setTried] = useState(false);
    const cf = useCustomForm('work_order', { state: 'open' });
    const save = useMutation({
        mutationFn: () => cmmsApi.create({ title, description, asset_id: asset ? Number(asset) : null, priority, assignee,
            due_at: due ? endOfDay(due) : undefined, checklist: steps.split('\n').map((s) => s.trim()).filter(Boolean), custom: cf.payload() }),
        onSuccess: (w) => {
            qc.invalidateQueries({ queryKey: ['cmms-wos'] });
            qc.invalidateQueries({ queryKey: ['cmms-kpis'] });
            onClose(w.id);
        },
        onError: (e) => { if (!cf.serverErrors(e)) toast.error(apiError(e)); },
    });
    const submit = () => {
        setTried(true);
        if (cf.validate() && title) save.mutate();
    };
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader><DialogTitle>{t('bld.cmms.new')}</DialogTitle></DialogHeader>
                <div className="space-y-5">
                    <FieldGroup title={t('vx.cmms.group_what')}>
                        <Field label={t('bld.cmms.title_field')} htmlFor="wo-title" error={tried && !title && t('vx.cmms.title_missing')} className="sm:col-span-2">
                            <Input id="wo-title" value={title} aria-invalid={tried && !title} onChange={(e) => setTitle(e.target.value)} />
                        </Field>
                        <Field label={t('bld.cmms.asset')} htmlFor="wo-asset">
                            <NativeSelect id="wo-asset" className="w-full" value={asset} onChange={(e) => setAsset(e.target.value)}>
                                <option value="">{t('vx.cmms.no_asset')}</option>
                                {(assets.data ?? []).map((a) => <option key={a.id} value={a.id}>{a.name} ({a.code})</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('bld.cmms.priority_field')}>
                            <Segmented label={t('bld.cmms.priority_field')} value={priority} onValueChange={setPriority} className="w-full"
                                options={PRIORITY_ORDER.map((p) => ({ value: p, label: t(`bld.cmms.priority.${p}`) }))} />
                        </Field>
                        <Field label={t('bld.cmms.description')} htmlFor="wo-description" optional className="sm:col-span-2">
                            <Textarea id="wo-description" rows={3} value={description} onChange={(e) => setDescription(e.target.value)} />
                        </Field>
                        <Field label={t('bld.cmms.checklist_lines')} htmlFor="wo-steps" optional hint={t('vx.cmms.steps_hint')} className="sm:col-span-2">
                            <Textarea id="wo-steps" rows={3} value={steps} placeholder={t('vx.cmms.steps_placeholder')} onChange={(e) => setSteps(e.target.value)} />
                        </Field>
                    </FieldGroup>
                    <FieldGroup title={t('vx.cmms.group_who')}>
                        <Field label={t('bld.cmms.assignee')} htmlFor="wo-assignee" optional hint={t('vx.cmms.assignee_hint')}>
                            <Input id="wo-assignee" autoComplete="off" value={assignee} onChange={(e) => setAssignee(e.target.value)} />
                        </Field>
                        <Field label={t('vx.cmms.due_field')} htmlFor="wo-due" optional>
                            <Input id="wo-due" type="date" value={due} onChange={(e) => setDue(e.target.value)} />
                        </Field>
                    </FieldGroup>
                    {cf.has && <div className="border-t pt-4"><CustomFieldsForm {...cf.formProps} idPrefix="wo-cf" /></div>}
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onClose()}>{t('common.cancel')}</Button>
                    <Button onClick={submit} disabled={save.isPending}>{t('vx.cmms.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
