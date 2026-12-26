import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, CheckCircle2, Download } from '@/components/icons';

import {
    canApply, DeletePlan, engineeringApi, fileToBase64, InstantiateRequest, Plan, RenamePlan,
} from '@/api/engineering';
import { gatewaysApi } from '@/api/gateways';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { driverLabel, gatewayName, isCalculated } from '@/lib/gatewayDrivers';
import { useAuthStore } from '@/stores/useAuthStore';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import { Section } from '@/components/verticals/kit';
import { FormSection } from '@/components/calc/FormSection';
import { EngineeringSteps } from '@/components/engineering/EngineeringSteps';
import { FileField } from '@/components/engineering/FileField';
import { TemplateDialog } from '@/components/engineering/TemplateDialog';
import { DeleteView, PlanView, RenameView, RunsTable } from '@/components/engineering/views';

type Source = 'template' | 'ede' | 'scan' | 'haystack' | 'rename' | 'delete';
type Step = 0 | 1 | 2;
type Preview = { kind: 'plan'; plan: Plan } | { kind: 'rename'; plan: RenamePlan } | { kind: 'delete'; plan: DeletePlan };

const GROUPS: { id: 'create' | 'change'; sources: Source[] }[] = [
    { id: 'create', sources: ['template', 'ede', 'scan', 'haystack'] },
    { id: 'change', sources: ['rename', 'delete'] },
];

/** The form of one kind of operation: what it does, then its fields. */
function SourceForm({ value, children }: { value: Source; children: ReactNode }) {
    const { t } = useTranslation();
    return (
        <TabsContent value={value} className="mt-0 space-y-5 p-4 sm:p-5">
            <div className="space-y-1">
                <h2 className="text-lg font-semibold">{t(`engineering.source.${value}`)}</h2>
                <p className="max-w-[72ch] text-sm text-muted-foreground">{t(`engineering.${value}.help`)}</p>
            </div>
            {children}
        </TabsContent>
    );
}

function Check({ checked, onChange, disabled, children }: { checked: boolean; onChange: (v: boolean) => void; disabled?: boolean; children: ReactNode }) {
    return (
        <label className="flex w-fit items-center gap-2 text-sm has-disabled:text-muted-foreground max-sm:min-h-10">
            <Checkbox checked={checked} disabled={disabled} onCheckedChange={onChange} />{children}
        </label>
    );
}

/** "device={n+1000}" lines as variables. */
function parseVars(text: string): Record<string, string> {
    const out: Record<string, string> = {};
    for (const line of text.split('\n')) {
        const i = line.indexOf('=');
        if (i > 0) out[line.slice(0, i).trim()] = line.slice(i + 1).trim();
    }
    return out;
}

export default function EngineeringPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const [source, setSource] = useState<Source>('template');
    const [step, setStep] = useState<Step>(0);
    const [busy, setBusy] = useState(false);
    const [preview, setPreview] = useState<Preview | null>(null);
    const [onlyChanges, setOnlyChanges] = useState(true);

    // Template instantiation.
    const [template, setTemplate] = useState('');
    const [mode, setMode] = useState<'sheet' | 'range'>('sheet');
    const [sheet, setSheet] = useState<File | null>(null);
    const [rangeFrom, setRangeFrom] = useState(1);
    const [rangeTo, setRangeTo] = useState(10);
    const [rangeName, setRangeName] = useState('AHU{n:03}');
    const [rangeVars, setRangeVars] = useState('device={n+1000}\nbase=1');
    const [gatewayId, setGatewayId] = useState<number | ''>('');
    // Template editor.
    const [editorOpen, setEditorOpen] = useState(false);
    // EDE and scan.
    const [ede, setEde] = useState<File | null>(null);
    const [edeStates, setEdeStates] = useState<File | null>(null);
    const [edeUnits, setEdeUnits] = useState<File | null>(null);
    const [machines, setMachines] = useState(true);
    const [recognize, setRecognize] = useState(true);
    const [alarms, setAlarms] = useState(false);
    // Haystack.
    const [grid, setGrid] = useState<File | null>(null);
    const [filter, setFilter] = useState('');
    // Rename and delete.
    const [selMachine, setSelMachine] = useState('');
    const [selRole, setSelRole] = useState('');
    const [selAlias, setSelAlias] = useState('');
    const [selTemplate, setSelTemplate] = useState('');
    const [find, setFind] = useState('');
    const [replace, setReplace] = useState('');
    const [regex, setRegex] = useState(false);
    const [field, setField] = useState<'alias' | 'machine'>('alias');
    const [addMarkers, setAddMarkers] = useState('');
    const [removeMarkers, setRemoveMarkers] = useState('');
    const [deleteMachines, setDeleteMachines] = useState(true);

    const templates = useQuery({ queryKey: ['engineering', 'templates'], queryFn: engineeringApi.templates });
    const gateways = useQuery({ queryKey: ['gateways'], queryFn: () => gatewaysApi.getAll() });
    const runs = useQuery({ queryKey: ['engineering', 'runs'], queryFn: engineeringApi.runs, enabled: step === 2 });
    const bacnetGateways = (gateways.data ?? []).filter((g) => g.driver_type === 'BACNET_IP');

    const selector = () => ({
        gateway_id: gatewayId || undefined, machine: selMachine || undefined, role: selRole || undefined,
        alias: selAlias || undefined, template: selTemplate || undefined, regex,
    });
    const words = (s: string) => s.split(/[\s,]+/).filter(Boolean);

    async function instantiateBody(): Promise<InstantiateRequest> {
        const body: InstantiateRequest = { template, defaults: { gateway_id: gatewayId || undefined } };
        if (mode === 'sheet') {
            if (!sheet) throw new Error(t('engineering.need_file'));
            body.sheet_base64 = await fileToBase64(sheet);
        } else {
            body.range = { from: rangeFrom, to: rangeTo, name: rangeName, vars: parseVars(rangeVars), gateway: gatewayId ? String(gatewayId) : undefined };
        }
        return body;
    }

    async function bacnetBody(): Promise<Record<string, unknown>> {
        const options = { gateway_id: gatewayId || 0, machines, recognize, alarms };
        if (source === 'scan') return { options };
        if (!ede) throw new Error(t('engineering.need_file'));
        return {
            options,
            main_base64: await fileToBase64(ede),
            state_texts_base64: edeStates ? await fileToBase64(edeStates) : '',
            units_base64: edeUnits ? await fileToBase64(edeUnits) : '',
        };
    }

    async function run(apply: boolean) {
        setBusy(true);
        try {
            let next: Preview;
            switch (source) {
                case 'template': {
                    const body = await instantiateBody();
                    next = { kind: 'plan', plan: await (apply ? engineeringApi.apply(body) : engineeringApi.preview(body)) };
                    break;
                }
                case 'ede': case 'scan': {
                    const body = await bacnetBody();
                    const call = source === 'ede'
                        ? (apply ? engineeringApi.edeApply : engineeringApi.edePreview)
                        : (apply ? engineeringApi.scanApply : engineeringApi.scanPreview);
                    next = { kind: 'plan', plan: await call(body) };
                    break;
                }
                case 'haystack': {
                    if (!grid) throw new Error(t('engineering.need_file'));
                    const body = { content: await grid.text(), options: { gateway_id: gatewayId || 0 } };
                    next = { kind: 'plan', plan: await (apply ? engineeringApi.haystackApply(body) : engineeringApi.haystackPreview(body)) };
                    break;
                }
                case 'rename': {
                    const body = { selector: selector(), field, find, replace, regex, add_markers: words(addMarkers), remove_markers: words(removeMarkers) };
                    next = { kind: 'rename', plan: await (apply ? engineeringApi.renameApply(body) : engineeringApi.renamePreview(body)) };
                    break;
                }
                default: {
                    const body = { selector: selector(), machines: deleteMachines, expect: preview?.kind === 'delete' ? preview.plan.count : undefined };
                    next = { kind: 'delete', plan: await (apply ? engineeringApi.deleteApply(body) : engineeringApi.deletePreview(body)) };
                }
            }
            setPreview(next);
            if (apply) {
                setStep(2);
                showApiSuccess(t('engineering.applied'));
                void qc.invalidateQueries({ queryKey: ['engineering', 'runs'] });
            } else {
                setStep(1);
            }
        } catch (e) {
            showApiError(e);
        } finally {
            setBusy(false);
        }
    }

    // What the preview needs before it is worth asking for.
    const missing = [
        source === 'template' && !template && t('engineering.template.label'),
        source === 'template' && mode === 'sheet' && !sheet && t('engineering.sheet'),
        source === 'ede' && !ede && t('engineering.ede.main'),
        source === 'haystack' && !grid && t('engineering.haystack.grid'),
        (source === 'ede' || source === 'scan' || source === 'haystack') && !gatewayId && t('engineering.sel.gateway'),
    ].filter(Boolean);

    const applicable = preview !== null && (
        preview.kind === 'plan' ? canApply(preview.plan)
            : preview.kind === 'rename' ? preview.plan.update > 0 && preview.plan.invalid === 0
                : preview.plan.count > 0);

    const applyLabel = preview?.kind === 'delete' ? t('engineering.delete.do', { count: preview.plan.count }) : t('engineering.apply');

    async function onApply() {
        const destructive = source === 'delete';
        const ok = await confirmAction({
            title: t(destructive ? 'engineering.confirm.delete_title' : 'engineering.confirm.title'),
            description: [destructive && t('engineering.delete.warning'), t('engineering.confirm.description')].filter(Boolean).join(' '),
            confirmLabel: applyLabel,
            destructive,
        });
        if (ok) await run(true);
    }

    async function exportGrid(format: 'zinc' | 'json') {
        try {
            const blob = await engineeringApi.haystackExport(format, filter);
            const a = document.createElement('a');
            a.href = URL.createObjectURL(blob);
            a.download = `haystack.${format === 'zinc' ? 'zinc' : 'json'}`;
            a.click();
            URL.revokeObjectURL(a.href);
        } catch (e) {
            showApiError(e);
        }
    }

    const allGateways = gateways.data ?? [];
    const devices = allGateways.filter((g) => !isCalculated(g.driver_type));
    const pickSource = (s: Source) => {
        setSource(s);
        setPreview(null);
        // Each kind lists its own gateways: one that is not in the new list would
        // stay chosen behind a field that shows none.
        const offered = s === 'ede' || s === 'scan' ? bacnetGateways : s === 'rename' || s === 'delete' ? allGateways : devices;
        if (gatewayId && !offered.some((g) => g.id === gatewayId)) setGatewayId('');
    };
    const gatewayField = (label: string, list: typeof allGateways, empty: string, hint?: string) => (
        <Field label={t(label)} htmlFor="eng-gateway" hint={hint}>
            <NativeSelect id="eng-gateway" className="w-full" value={gatewayId} onChange={(e) => setGatewayId(e.target.value ? Number(e.target.value) : '')}>
                <option value="">{t(empty)}</option>
                {list.map((g) => <option key={g.id} value={g.id}>{gatewayName(g)}{!isCalculated(g.driver_type) && ` (${driverLabel(g.driver_type)})`}</option>)}
            </NativeSelect>
        </Field>
    );
    const bacnetField = gatewayField('engineering.bacnet_gateway', bacnetGateways, 'engineering.choose_gateway',
        gateways.data && bacnetGateways.length === 0 ? t('engineering.no_bacnet') : undefined);

    const text = (id: string, label: string, value: string, set: (v: string) => void, placeholder?: string) => (
        <Field label={t(label)} htmlFor={`eng-${id}`}>
            <Input id={`eng-${id}`} value={value} onChange={(e) => set(e.target.value)} placeholder={placeholder} />
        </Field>
    );
    const selectorFields = (
        <FormSection title={t('engineering.rename.which')}>
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
                {text('sel-alias', 'engineering.sel.alias', selAlias, setSelAlias)}
                {text('sel-machine', 'engineering.sel.machine', selMachine, setSelMachine)}
                {gatewayField('engineering.sel.gateway', allGateways, 'engineering.all_gateways')}
                {text('sel-role', 'engineering.sel.role', selRole, setSelRole, 'supply_temp')}
                {text('sel-template', 'engineering.sel.template', selTemplate, setSelTemplate, 'ahu')}
            </div>
            <Check checked={regex} onChange={setRegex}>{t('engineering.sel.regex')}</Check>
        </FormSection>
    );
    const bacnetOptions = (
        <FormSection title={t('engineering.bacnet.options')}>
            <div className="space-y-2">
                <Check checked={machines} onChange={setMachines}>{t('engineering.bacnet.machines')}</Check>
                <Check checked={recognize} disabled={!machines} onChange={setRecognize}>{t('engineering.bacnet.recognize')}</Check>
                <Check checked={alarms} onChange={setAlarms}>{t('engineering.bacnet.alarms')}</Check>
            </div>
        </FormSection>
    );

    return (
        <div className="space-y-5">
            <PageHeader title={t('engineering.title')} description={t('engineering.description')} />
            <EngineeringSteps step={step} />

            {step === 0 && (
                <>
                    <Tabs value={source} orientation="vertical" onValueChange={(v) => pickSource(v as Source)}
                        className="overflow-hidden rounded-lg border bg-card lg:grid lg:grid-cols-[16rem_minmax(0,1fr)]">
                        <TabsList className="max-lg:px-2 lg:flex-col lg:gap-0 lg:overflow-visible lg:border-b-0 lg:border-r lg:pb-3">
                            {GROUPS.map((g) => [
                                <span key={g.id} role="presentation" className="hidden pb-1 pl-[1.1875rem] pr-4 pt-4 text-xs font-semibold lg:block">{t(`engineering.group.${g.id}`)}</span>,
                                ...g.sources.map((s) => (
                                    <TabsTrigger key={s} value={s}
                                        className="lg:mb-0 lg:justify-start lg:border-b-0 lg:border-l-[3px] lg:px-4 lg:text-foreground lg:hover:bg-accent lg:data-[state=active]:bg-primary/8">
                                        {t(`engineering.source.${s}`)}
                                    </TabsTrigger>
                                )),
                            ])}
                        </TabsList>

                        <div className="flex min-w-0 flex-col">
                            <SourceForm value="template">
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <Field label={t('engineering.template.label')} htmlFor="eng-template"
                                        hint={templates.data?.length === 0 ? t('engineering.template.none') : undefined}
                                        action={<Button variant="link" className="h-auto p-0 max-sm:min-h-0" onClick={() => setEditorOpen(true)}>{t('engineering.template.editor')}</Button>}>
                                        <NativeSelect id="eng-template" className="w-full" value={template} onChange={(e) => setTemplate(e.target.value)}>
                                            <option value="">{t('engineering.template.choose')}</option>
                                            {(templates.data ?? []).map((tp) => <option key={tp.key} value={tp.key}>{tp.name} ({tp.key})</option>)}
                                        </NativeSelect>
                                    </Field>
                                    {gatewayField('engineering.default_gateway', devices, 'engineering.any_gateway', t('engineering.default_gateway_hint'))}
                                </div>
                                <FormSection title={t('engineering.instances')}>
                                    <Segmented value={mode} onValueChange={setMode} label={t('engineering.instances')}
                                        options={[{ value: 'sheet', label: t('engineering.mode.sheet') }, { value: 'range', label: t('engineering.mode.range') }]} />
                                    {mode === 'sheet' ? (
                                        <FileField label={t('engineering.sheet')} hint={t('engineering.sheet_hint')} accept=".csv,.xlsx,.txt" file={sheet} onFile={setSheet} className="max-w-xl" />
                                    ) : (
                                        <div className="grid grid-cols-2 gap-3 sm:grid-cols-[6rem_6rem_minmax(0,1fr)]">
                                            <Field label={t('engineering.range.from')} htmlFor="eng-from">
                                                <Input id="eng-from" type="number" value={rangeFrom} onChange={(e) => setRangeFrom(Number(e.target.value))} />
                                            </Field>
                                            <Field label={t('engineering.range.to')} htmlFor="eng-to">
                                                <Input id="eng-to" type="number" value={rangeTo} onChange={(e) => setRangeTo(Number(e.target.value))} />
                                            </Field>
                                            <Field label={t('engineering.range.name')} htmlFor="eng-name" hint={t('engineering.range.name_hint')} className="max-sm:col-span-2">
                                                <Input id="eng-name" className="font-mono" value={rangeName} onChange={(e) => setRangeName(e.target.value)} />
                                            </Field>
                                            <Field label={t('engineering.range.vars')} htmlFor="eng-vars" hint={t('engineering.range.vars_hint')} className="col-span-full">
                                                <Textarea id="eng-vars" rows={3} value={rangeVars} onChange={(e) => setRangeVars(e.target.value)} className="font-mono" />
                                            </Field>
                                        </div>
                                    )}
                                </FormSection>
                            </SourceForm>

                            <SourceForm value="ede">
                                <div className="grid gap-3 sm:grid-cols-2">
                                    {bacnetField}
                                    <FileField label={t('engineering.ede.main')} accept=".csv,.txt" file={ede} onFile={setEde} />
                                    <FileField label={t('engineering.ede.states')} optional accept=".csv,.txt" file={edeStates} onFile={setEdeStates} />
                                    <FileField label={t('engineering.ede.units')} optional accept=".csv,.txt" file={edeUnits} onFile={setEdeUnits} />
                                </div>
                                {bacnetOptions}
                            </SourceForm>

                            <SourceForm value="scan">
                                <div className="max-w-md">{bacnetField}</div>
                                {bacnetOptions}
                            </SourceForm>

                            <SourceForm value="haystack">
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <FileField label={t('engineering.haystack.grid')} accept=".zinc,.json,.txt" file={grid} onFile={setGrid} />
                                    {gatewayField('engineering.target_gateway', devices, 'engineering.choose_gateway')}
                                </div>
                            </SourceForm>

                            <SourceForm value="rename">
                                {selectorFields}
                                <FormSection title={t('engineering.rename.what')}>
                                    <Segmented value={field} onValueChange={setField} label={t('engineering.rename.field')}
                                        options={[{ value: 'alias', label: t('engineering.rename.field_alias') }, { value: 'machine', label: t('engineering.rename.field_machine') }]} />
                                    <div className="grid gap-3 sm:grid-cols-2">
                                        {text('find', 'engineering.rename.find', find, setFind)}
                                        {text('replace', 'engineering.rename.replace', replace, setReplace)}
                                        {text('add-markers', 'engineering.rename.add_markers', addMarkers, setAddMarkers, 'critical')}
                                        {text('remove-markers', 'engineering.rename.remove_markers', removeMarkers, setRemoveMarkers)}
                                    </div>
                                </FormSection>
                            </SourceForm>

                            <SourceForm value="delete">
                                <Alert variant="warning"><AlertTriangle aria-hidden /><AlertDescription>{t('engineering.delete.warning')}</AlertDescription></Alert>
                                {selectorFields}
                                <Check checked={deleteMachines} onChange={setDeleteMachines}>{t('engineering.delete.machines')}</Check>
                            </SourceForm>

                            <div className="mt-auto flex flex-wrap items-center justify-between gap-3 border-t px-4 py-3 sm:px-5">
                                <p className="text-sm text-muted-foreground">
                                    {missing.length > 0 ? t('calcPage.missing', { what: missing.join(', ') }) : t('engineering.preview_note')}
                                </p>
                                <Button disabled={busy || missing.length > 0} onClick={() => void run(false)} className="max-sm:w-full">{t('engineering.preview')}</Button>
                            </div>
                        </div>
                    </Tabs>

                    {source === 'haystack' && (
                        <Section title={t('engineering.haystack.export_title')} description={t('engineering.haystack.export_desc')}>
                            <div className="grid gap-3 rounded-lg border bg-card p-4 sm:grid-cols-[minmax(0,1fr)_auto]">
                                <Field label={t('engineering.haystack.filter')} optional htmlFor="eng-filter" hint={t('engineering.haystack.filter_hint')}>
                                    <Input id="eng-filter" className="font-mono" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="equip and ahu" />
                                </Field>
                                <div className="flex flex-wrap gap-2 sm:mt-[1.625rem]">
                                    <Button variant="outline" onClick={() => void exportGrid('zinc')}><Download size={16} aria-hidden /> {t('engineering.haystack.export_zinc')}</Button>
                                    <Button variant="outline" onClick={() => void exportGrid('json')}><Download size={16} aria-hidden /> {t('engineering.haystack.export_json')}</Button>
                                </div>
                            </div>
                        </Section>
                    )}
                </>
            )}

            {step === 1 && preview && (
                <div className="space-y-4">
                    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
                        <div className="min-w-0">
                            <h2 className="text-lg font-semibold">{t(`engineering.source.${source}`)}</h2>
                            {(!isAdmin || !applicable) && (
                                <p className="text-sm text-muted-foreground">
                                    {t(!isAdmin ? 'engineering.admin_only'
                                        : (preview.kind === 'plan' ? (preview.plan.problems?.length ?? 0) + preview.plan.summary.invalid + preview.plan.summary.machines_invalid > 0
                                            : preview.kind === 'rename' && preview.plan.invalid > 0) ? 'engineering.blocked' : 'engineering.nothing_to_do')}
                                </p>
                            )}
                        </div>
                        <div className="flex flex-wrap gap-2">
                            <Button variant="outline" onClick={() => setStep(0)}>{t('engineering.back')}</Button>
                            <Button variant="outline" disabled={busy} onClick={() => void run(false)}>{t('engineering.refresh')}</Button>
                            <Button disabled={busy || !isAdmin || !applicable} variant={source === 'delete' ? 'destructive' : 'default'}
                                onClick={() => void onApply()}>{applyLabel}</Button>
                        </div>
                    </div>
                    {preview.kind === 'plan' && <Check checked={onlyChanges} onChange={setOnlyChanges}>{t('engineering.only_changes')}</Check>}
                    {preview.kind === 'plan' && <PlanView plan={preview.plan} onlyChanges={onlyChanges} />}
                    {preview.kind === 'rename' && <RenameView plan={preview.plan} />}
                    {preview.kind === 'delete' && preview.plan.count > 0 && <DeleteView plan={preview.plan} />}
                </div>
            )}

            {step === 2 && (
                <div className="space-y-6">
                    <div className="flex flex-wrap items-start gap-3">
                        <Alert variant="success" className="min-w-0 flex-1 basis-80">
                            <CheckCircle2 aria-hidden />
                            <AlertDescription className="font-medium">
                                {preview?.kind === 'plan' && preview.plan.result ? t('engineering.report.result', preview.plan.result)
                                    : preview?.kind === 'delete' ? t('engineering.delete.done', { count: preview.plan.count }) : t('engineering.applied')}
                            </AlertDescription>
                        </Alert>
                        <Button className="mt-1" onClick={() => { setStep(0); setPreview(null); }}>{t('engineering.again')}</Button>
                    </div>
                    {preview?.kind === 'plan' && <PlanView plan={preview.plan} onlyChanges />}
                    {preview?.kind === 'rename' && <RenameView plan={preview.plan} />}
                    <Section title={t('engineering.report.runs')}>
                        <QueryState isLoading={runs.isLoading} error={runs.error} onRetry={() => void runs.refetch()} errorTitle={t('engineering.report.runs_failed')}>
                            <RunsTable runs={runs.data ?? []} />
                        </QueryState>
                    </Section>
                </div>
            )}

            <TemplateDialog open={editorOpen} onClose={() => setEditorOpen(false)} canSave={isAdmin}
                templates={templates.data ?? []} chosen={templates.data?.find((x) => x.key === template)}
                onSaved={(key) => {
                    setTemplate(key);
                    void qc.invalidateQueries({ queryKey: ['engineering', 'templates'] });
                }}
                onDeleted={() => {
                    setTemplate('');
                    void qc.invalidateQueries({ queryKey: ['engineering', 'templates'] });
                }} />
        </div>
    );
}
