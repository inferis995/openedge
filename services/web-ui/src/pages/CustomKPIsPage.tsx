import { useState, useMemo, type ReactNode } from 'react';
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { Pencil, Plus, Target, Trash2 } from '@/components/icons';
import { useTranslation } from 'react-i18next';

import {
    customKPIsApi, CustomKPI, CreateCustomKPIDto, AggregationType,
    AGGREGATION_LABELS, WINDOW_PRESETS,
} from '@/api/customKPIs';
import { tagsApi } from '@/api/tags';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import {
    Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table';
import {
    Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from '@/components/ui/dialog';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import i18n from '@/i18n';
import { PageHeader } from '@/components/ui/page-header';
import { NativeSelect } from '@/components/ui/native-select';

/** A part of the form: its title and a line above, no box. */
const Part = ({ title, children }: { title: string; children: ReactNode }) => (
    <section className="space-y-3 border-t pt-4 first:border-t-0 first:pt-0">
        <h3 className="text-sm font-semibold">{title}</h3>
        {children}
    </section>
);

const CustomKPIsPage = () => {
    const { t: tr } = useTranslation();
    const qc = useQueryClient();
    const { data: kpis = [], isLoading, error, refetch } = useQuery({
        queryKey: ['custom-kpis'],
        queryFn: customKPIsApi.list,
    });
    const { data: tags = [] } = useQuery({
        queryKey: ['tags-with-hierarchy'],
        queryFn: tagsApi.getAllWithHierarchy,
        staleTime: 60_000,
    });

    const tagById = useMemo(() => {
        const m: Record<number, { alias?: string; code: string }> = {};
        tags.forEach((t) => { m[t.id] = { alias: t.alias, code: t.code }; });
        return m;
    }, [tags]);

    // The form, for a new KPI and for a change.
    const [editorOpen, setEditorOpen] = useState(false);
    const [editingId, setEditingId] = useState<number | null>(null);
    const [name, setName] = useState('');
    const [tagID, setTagID] = useState<number | ''>('');
    const [aggregation, setAggregation] = useState<AggregationType>('avg');
    const [windowMinutes, setWindowMinutes] = useState<number>(1440);
    const [unit, setUnit] = useState('');
    const [multiplier, setMultiplier] = useState<string>('1');
    const [goodWhen, setGoodWhen] = useState<'up' | 'down'>('up');
    const [target, setTarget] = useState<string>('');
    const [active, setActive] = useState(true);

    const openCreate = () => {
        setEditingId(null);
        setName(''); setTagID(''); setAggregation('avg');
        setWindowMinutes(1440); setUnit(''); setMultiplier('1');
        setGoodWhen('up'); setTarget(''); setActive(true);
        setEditorOpen(true);
    };

    const openEdit = (k: CustomKPI) => {
        setEditingId(k.id);
        setName(k.name); setTagID(k.tag_id); setAggregation(k.aggregation);
        setWindowMinutes(k.window_minutes); setUnit(k.unit ?? '');
        setMultiplier(String(k.multiplier ?? 1));
        setGoodWhen(k.good_when); setTarget(k.target_value != null ? String(k.target_value) : '');
        setActive(k.active);
        setEditorOpen(true);
    };

    const saveMutation = useMutation({
        mutationFn: async () => {
            if (tagID === '') throw new Error(tr('customKpis.pick_tag_error'));
            const data: CreateCustomKPIDto = {
                name: name.trim(),
                tag_id: Number(tagID),
                aggregation,
                window_minutes: windowMinutes,
                unit: unit.trim(),
                multiplier: parseFloat(multiplier) || 1,
                good_when: goodWhen,
                target_value: target.trim() === '' ? null : parseFloat(target),
                active,
            };
            if (editingId !== null) await customKPIsApi.update(editingId, data);
            else await customKPIsApi.create(data);
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['custom-kpis'] });
            showApiSuccess(tr('customKpis.saved'));
            setEditorOpen(false);
        },
        onError: (e) => showApiError(e, tr('customKpis.save_failed')),
    });

    const deleteMutation = useMutation({
        mutationFn: (id: number) => customKPIsApi.delete(id),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['custom-kpis'] });
            showApiSuccess(tr('customKpis.deleted'));
        },
        onError: (e) => showApiError(e, tr('customKpis.delete_failed')),
    });

    const windowName = (minutes: number) => {
        const preset = WINDOW_PRESETS.find((p) => p.value === minutes);
        if (preset) return tr(`customKpis.window_${minutes}`, { defaultValue: preset.label });
        return minutes >= 60
            ? `${(minutes / 60).toLocaleString(i18n.language, { maximumFractionDigits: 1 })} h`
            : `${minutes} min`;
    };
    // A period set through the API may be none of the presets: it stays in the list, or the first one would show in its place.
    const windowChoices = [...new Set([...WINDOW_PRESETS.map((p) => p.value as number), windowMinutes])].sort((x, y) => x - y);
    const aggregationName = (a: AggregationType) => tr(`customKpis.agg_${a}`, { defaultValue: AGGREGATION_LABELS[a] });

    return (
        <div className="space-y-6">
            <PageHeader
                title={tr('customKpis.title')}
                description={tr('customKpis.subtitle')}
                actions={<Button onClick={openCreate}><Plus size={16} /> {tr('customKpis.new')}</Button>}
            />

            {isLoading ? <PageSkeleton variant="table" rows={4} />
                : error ? <ErrorState error={error} onRetry={() => void refetch()} />
                    : kpis.length === 0 ? (
                        <Card>
                            <EmptyState icon={Target} title={tr('customKpis.empty')} description={tr('customKpis.empty_hint')}
                                action={<Button variant="outline" onClick={openCreate}><Plus size={16} /> {tr('customKpis.new')}</Button>} />
                        </Card>
                    ) : (
                        <Card className="overflow-hidden">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>KPI</TableHead>
                                        <TableHead>{tr('customKpis.col_tag')}</TableHead>
                                        <TableHead>{tr('customKpis.calculation')}</TableHead>
                                        <TableHead>{tr('customKpis.window')}</TableHead>
                                        <TableHead className="text-right">{tr('customKpis.target')}</TableHead>
                                        <TableHead>{tr('customKpis.status')}</TableHead>
                                        <TableHead><span className="sr-only">{tr('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {kpis.map((k) => {
                                        const tag = tagById[k.tag_id];
                                        return (
                                            <TableRow key={k.id} className={cn(!k.active && 'text-muted-foreground')}>
                                                <TableCell className="font-medium">{k.name}</TableCell>
                                                <TableCell>{tag?.alias || <span className="font-mono">{tag?.code ?? `#${k.tag_id}`}</span>}</TableCell>
                                                <TableCell>{aggregationName(k.aggregation)}</TableCell>
                                                <TableCell>{windowName(k.window_minutes)}</TableCell>
                                                <TableCell className="whitespace-nowrap text-right">
                                                    {k.target_value != null
                                                        ? <span>
                                                            <span className="text-muted-foreground">{tr(k.good_when === 'down' ? 'customKpis.at_most' : 'customKpis.at_least')}</span>
                                                            {' '}{k.target_value.toLocaleString(i18n.language, { maximumFractionDigits: 3 })}
                                                            {k.unit && <span className="text-muted-foreground"> {k.unit}</span>}
                                                        </span>
                                                        : <span className="text-muted-foreground">–</span>}
                                                </TableCell>
                                                <TableCell><StatusBadge tone={k.active ? 'good' : 'neutral'}>{tr(k.active ? 'customKpis.active' : 'customKpis.inactive')}</StatusBadge></TableCell>
                                                <TableCell>
                                                    <RowActions label={k.name} actions={[
                                                        { id: 'edit', label: tr('common.edit'), icon: Pencil, onSelect: () => openEdit(k) },
                                                        {
                                                            id: 'delete', label: tr('common.delete'), icon: Trash2, destructive: true, separatorBefore: true,
                                                            onSelect: () => void confirmAction({ title: i18n.t('ask.delete_named', { name: k.name }), destructive: true }).then((ok) => { if (ok) deleteMutation.mutate(k.id); }),
                                                        },
                                                    ]} />
                                                </TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        </Card>
                    )}

            <Dialog open={editorOpen} onOpenChange={setEditorOpen}>
                <DialogContent className="max-w-xl">
                    <DialogHeader>
                        <DialogTitle>{editingId !== null ? tr('customKpis.edit_title') : tr('customKpis.new_title')}</DialogTitle>
                        <DialogDescription>{tr('customKpis.dialog_desc')}</DialogDescription>
                    </DialogHeader>
                    <div className="space-y-5">
                        <Part title={tr('customKpis.part_calc')}>
                            <div className="grid gap-4 sm:grid-cols-2">
                                <Field label={tr('common.name')} htmlFor="ck-name" className="sm:col-span-2">
                                    <Input id="ck-name" value={name} onChange={(e) => setName(e.target.value)}
                                        placeholder={tr('customKpis.name_placeholder')} />
                                </Field>
                                <Field label={tr('customKpis.source_tag')} htmlFor="ck-tag" className="sm:col-span-2">
                                    <NativeSelect id="ck-tag" value={tagID} onChange={(e) => setTagID(e.target.value === '' ? '' : Number(e.target.value))}
                                        className="w-full">
                                        <option value="">{tr('customKpis.select_placeholder')}</option>
                                        {tags.map((t) => (
                                            <option key={t.id} value={t.id}>
                                                {t.alias || t.code}{t.gateway_name ? ` (${t.gateway_name})` : ''}
                                            </option>
                                        ))}
                                    </NativeSelect>
                                </Field>
                                <Field label={tr('customKpis.calculation')} htmlFor="ck-agg">
                                    <NativeSelect id="ck-agg" value={aggregation} onChange={(e) => setAggregation(e.target.value as AggregationType)} className="w-full">
                                        {(Object.keys(AGGREGATION_LABELS) as AggregationType[]).map((k) => (
                                            <option key={k} value={k}>{aggregationName(k)}</option>
                                        ))}
                                    </NativeSelect>
                                </Field>
                                <Field label={tr('customKpis.window')} htmlFor="ck-win">
                                    <NativeSelect id="ck-win" value={windowMinutes} onChange={(e) => setWindowMinutes(Number(e.target.value))} className="w-full">
                                        {windowChoices.map((m) => <option key={m} value={m}>{windowName(m)}</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={tr('customKpis.multiplier')} htmlFor="ck-mult" hint={tr('customKpis.multiplier_hint')}>
                                    <Input id="ck-mult" type="number" step="0.001" value={multiplier} className="w-32 text-right max-sm:w-full"
                                        onChange={(e) => setMultiplier(e.target.value)} placeholder="1" />
                                </Field>
                                <Field label={tr('customKpis.unit')} htmlFor="ck-unit" optional>
                                    <Input id="ck-unit" value={unit} onChange={(e) => setUnit(e.target.value)} className="w-32 max-sm:w-full"
                                        placeholder={tr('customKpis.unit_placeholder')} />
                                </Field>
                            </div>
                        </Part>
                        <Part title={tr('customKpis.target')}>
                            <div className="grid gap-4 sm:grid-cols-2">
                                <Field label={tr('customKpis.good_when')} htmlFor="ck-good">
                                    <NativeSelect id="ck-good" value={goodWhen} onChange={(e) => setGoodWhen(e.target.value as 'up' | 'down')} className="w-full">
                                        <option value="up">{tr('customKpis.good_up')}</option>
                                        <option value="down">{tr('customKpis.good_down')}</option>
                                    </NativeSelect>
                                </Field>
                                <Field label={tr(goodWhen === 'down' ? 'customKpis.target_max' : 'customKpis.target_min')} htmlFor="ck-target" optional>
                                    <div className="flex items-center gap-2">
                                        <Input id="ck-target" type="number" step="0.01" value={target} className="w-32 text-right max-sm:w-full"
                                            onChange={(e) => setTarget(e.target.value)} placeholder={tr('customKpis.target_placeholder')} />
                                        {unit && <span className="text-sm text-muted-foreground">{unit}</span>}
                                    </div>
                                </Field>
                            </div>
                        </Part>
                        <div className="flex items-center gap-2.5 border-t pt-4">
                            <Switch id="ck-active" checked={active} onCheckedChange={setActive} />
                            <Label htmlFor="ck-active" className="cursor-pointer">{tr('customKpis.active_label')}</Label>
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEditorOpen(false)}>{tr('common.cancel')}</Button>
                        <Button onClick={() => saveMutation.mutate()}
                            disabled={!name.trim() || tagID === '' || saveMutation.isPending}>
                            {saveMutation.isPending ? tr('customKpis.saving') : (editingId !== null ? tr('common.save') : tr('common.create'))}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default CustomKPIsPage;
