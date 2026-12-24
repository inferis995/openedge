import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { SlidersHorizontal } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { RowActions } from '@/components/table/RowActions';
import { tagsApi } from '@/api/tags';
import { energyApi, type Variable } from '@/api/energy';
import { FieldGroup, numOrNull, TagOptions } from '@/components/energy/common';
import { parseDayValues } from '@/components/energy/period';
import { localDay } from '@/lib/automation';
import { confirmAction } from '@/lib/confirm';
import { apiError } from '@/lib/energyFormat';
import type { Tag } from '@/types';
import { ListHead } from './shared';

const newVariable = (): Variable => ({ name: '', unit: '', source: 'manual', tag_id: null, aggregate: 'delta', base_temp: null });

function VariableDialog({ initial, tags, saving, onSave, onClose }: { initial: Variable; tags: Tag[]; saving: boolean; onSave: (v: Variable) => void; onClose: () => void }) {
    const { t } = useTranslation();
    const [edit, setEdit] = useState(initial);
    const [tried, setTried] = useState(false);
    const errors = {
        name: !edit.name.trim() && t('energy.settings.need_name'),
        tag: edit.source !== 'manual' && !edit.tag_id && t(edit.source === 'tag' ? 'energy.settings.need_tag' : 'energy.settings.need_temperature'),
    };
    const save = () => {
        setTried(true);
        if (!errors.name && !errors.tag) onSave(edit);
    };
    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader><DialogTitle>{t(edit.id ? 'energy.settings.edit_variable' : 'energy.settings.new_variable')}</DialogTitle></DialogHeader>
                <FieldGroup>
                    <Field label={t('energy.meters.name')} htmlFor="ev-name" error={tried && errors.name}>
                        <Input id="ev-name" value={edit.name} onChange={(e) => setEdit({ ...edit, name: e.target.value })} />
                    </Field>
                    <Field label={t('energy.settings.unit')} htmlFor="ev-unit">
                        <Input id="ev-unit" className="sm:w-32" value={edit.unit} onChange={(e) => setEdit({ ...edit, unit: e.target.value })} />
                    </Field>
                    <Field label={t('energy.settings.source_kind')} htmlFor="ev-source" className="sm:col-span-2">
                        <NativeSelect id="ev-source" className="w-full" value={edit.source} onChange={(e) => setEdit({ ...edit, source: e.target.value as Variable['source'] })}>
                            {(['manual', 'tag', 'hdd', 'cdd'] as const).map((s) => <option key={s} value={s}>{t(`energy.settings.sources.${s}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    {edit.source !== 'manual' && (
                        <Field label={t(edit.source === 'tag' ? 'energy.meters.tag' : 'energy.settings.temperature_tag')} htmlFor="ev-tag" error={tried && errors.tag} className="sm:col-span-2">
                            <NativeSelect id="ev-tag" className="w-full" value={edit.tag_id ?? ''} onChange={(e) => setEdit({ ...edit, tag_id: numOrNull(e.target.value) })}>
                                <option value="">{t('energy.meters.no_tag')}</option>
                                <TagOptions tags={tags} />
                            </NativeSelect>
                        </Field>
                    )}
                    {edit.source === 'tag' && (
                        <Field label={t('energy.settings.aggregate')} htmlFor="ev-agg" className="sm:col-span-2">
                            <NativeSelect id="ev-agg" className="w-full" value={edit.aggregate} onChange={(e) => setEdit({ ...edit, aggregate: e.target.value })}>
                                {['delta', 'integral', 'avg', 'sum', 'max', 'min', 'last'].map((a) => <option key={a} value={a}>{t(`scheduledReports.agg.${a}`)}</option>)}
                            </NativeSelect>
                        </Field>
                    )}
                    {(edit.source === 'hdd' || edit.source === 'cdd') && (
                        <Field label={t('energy.settings.base_temp')} htmlFor="ev-base" optional hint={t('energy.settings.base_temp_hint')}>
                            <Input id="ev-base" type="number" step="any" className="sm:w-32" value={edit.base_temp ?? ''} onChange={(e) => setEdit({ ...edit, base_temp: numOrNull(e.target.value) })} />
                        </Field>
                    )}
                </FieldGroup>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={saving} onClick={save}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function ValuesDialog({ variable, onClose }: { variable: Variable; onClose: () => void }) {
    const { t } = useTranslation();
    const [text, setText] = useState(() => `${localDay()} `);
    const [wrong, setWrong] = useState('');
    const save = async () => {
        const { rows, bad } = parseDayValues(text);
        if (bad || rows.length === 0) {
            setWrong(bad ? t('energy.settings.bad_line', { line: bad }) : t('energy.settings.no_lines'));
            return;
        }
        try {
            await energyApi.putValues(variable.id as number, rows);
            onClose();
            toast.success(t('common.saved'));
        } catch (e) {
            toast.error(apiError(e));
        }
    };
    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-md">
                <DialogHeader><DialogTitle>{t('energy.settings.values_of', { name: variable.name })}</DialogTitle></DialogHeader>
                <Field label={variable.unit ? t('energy.settings.values_in', { unit: variable.unit }) : t('energy.settings.values')} htmlFor="ev-values" hint={t('energy.settings.values_hint')} error={wrong}>
                    <Textarea id="ev-values" rows={8} placeholder={`${localDay()} 12,5`} value={text} onChange={(e) => { setText(e.target.value); setWrong(''); }} />
                </Field>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={() => void save()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** What consumption depends on: pieces made, litres worked, how cold it was. */
export function VariablesTab({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: vars = [], isLoading, error, refetch } = useQuery({ queryKey: ['energy-variables'], queryFn: energyApi.variables });
    const { data: tags = [] } = useQuery({ queryKey: ['tags-all'], queryFn: () => tagsApi.getAllTags() });
    const [edit, setEdit] = useState<Variable | null>(null);
    const [values, setValues] = useState<Variable | null>(null);
    const save = useMutation({
        mutationFn: (v: Variable) => energyApi.saveVariable(v),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['energy-variables'] }); setEdit(null); toast.success(t('common.saved')); },
        onError: (e) => toast.error(apiError(e)),
    });
    const remove = async (v: Variable) => {
        if (!(await confirmAction({ title: t('energy.settings.delete_ask', { name: v.name }), destructive: true }))) return;
        try {
            await energyApi.deleteVariable(v.id as number);
        } catch (e) { toast.error(apiError(e)); }
        void qc.invalidateQueries({ queryKey: ['energy-variables'] });
    };
    const tagName = (id: number) => {
        const x = tags.find((y) => y.id === id);
        return x ? x.alias || x.code : `#${id}`;
    };
    const add = t('energy.settings.new_variable');
    return (
        <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()}>
            {vars.length === 0 ? (
                <Card>
                    <EmptyState icon={SlidersHorizontal} title={t('energy.settings.no_variables')} description={t('energy.settings.variables_help')}
                        action={admin && <Button onClick={() => setEdit(newVariable())}>{add}</Button>} />
                </Card>
            ) : (
                <div className="space-y-4">
                    <ListHead help={t('energy.settings.variables_help')} add={admin ? add : undefined} onAdd={() => setEdit(newVariable())} />
                    <div className="overflow-x-auto rounded-lg border bg-card">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('energy.settings.variable')}</TableHead>
                                    <TableHead>{t('energy.settings.unit')}</TableHead>
                                    <TableHead>{t('energy.settings.source_kind')}</TableHead>
                                    <TableHead>{t('energy.meters.tag')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {vars.map((v) => (
                                    <TableRow key={v.id}>
                                        <TableCell className="font-medium">{v.name}</TableCell>
                                        <TableCell>{v.unit || <span className="text-muted-foreground">—</span>}</TableCell>
                                        <TableCell>
                                            <div>{t(`energy.settings.sources.${v.source}`)}
                                                {v.base_temp !== null && <span className="text-muted-foreground"> {t('energy.settings.base_of', { temp: v.base_temp })}</span>}</div>
                                        </TableCell>
                                        <TableCell>{v.tag_id ? tagName(v.tag_id) : <span className="text-muted-foreground">—</span>}</TableCell>
                                        <TableCell>
                                            {admin && <RowActions label={v.name} actions={[
                                                ...(v.source === 'manual' ? [{ id: 'values', label: t('energy.settings.enter_values'), primary: true, onSelect: () => setValues(v) }] : []),
                                                { id: 'edit', label: t('common.edit'), onSelect: () => setEdit({ ...v }) },
                                                { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void remove(v) },
                                            ]} />}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </div>
            )}
            {edit && <VariableDialog initial={edit} tags={tags} saving={save.isPending} onSave={(v) => save.mutate(v)} onClose={() => setEdit(null)} />}
            {values && <ValuesDialog variable={values} onClose={() => setValues(null)} />}
        </QueryState>
    );
}
