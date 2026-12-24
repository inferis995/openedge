import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, Download, Layers } from '@/components/icons';

import {
    canApply, DeletePlan, engineeringApi, fileToBase64, InstantiateRequest, Plan, RenamePlan, Template,
} from '@/api/engineering';
import { gatewaysApi } from '@/api/gateways';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { PageHeader } from '@/components/ui/page-header';
import { NativeSelect } from '@/components/ui/native-select';
import { DeleteView, PlanView, RenameView, RunsTable } from '@/components/engineering/views';

type Source = 'template' | 'ede' | 'scan' | 'haystack' | 'rename' | 'delete';
type Step = 0 | 1 | 2;
type Preview = { kind: 'plan'; plan: Plan } | { kind: 'rename'; plan: RenamePlan } | { kind: 'delete'; plan: DeletePlan };

const MODELS = ['ahu', 'fcu', 'vav', 'chiller', 'boiler', 'pump', 'panel', 'genset', 'fire_zone'];

function Stepper({ step }: { step: Step }) {
    const { t } = useTranslation();
    const steps = [t('engineering.step.source'), t('engineering.step.preview'), t('engineering.step.report')];
    return (
        <ol className="flex flex-wrap items-center gap-2 text-sm">
            {steps.map((label, i) => (
                <li key={label} className="flex items-center gap-2">
                    <span className={cn('flex size-6 items-center justify-center rounded-full border text-xs',
                        i < step && 'border-primary bg-primary text-primary-foreground', i === step && 'border-primary text-primary')}>
                        {i < step ? <Check className="size-4" /> : i + 1}
                    </span>
                    <span className={i === step ? 'font-medium' : 'text-muted-foreground'}>{label}</span>
                    {i < steps.length - 1 && <span className="text-muted-foreground">→</span>}
                </li>
            ))}
        </ol>
    );
}

function Field({ label, children, hint }: { label: string; children: React.ReactNode; hint?: string }) {
    return (
        <div className="space-y-1">
            <Label>{label}</Label>
            {children}
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
}

function FileInput({ onFile, accept }: { onFile: (f: File | null) => void; accept: string }) {
    return <Input type="file" accept={accept} onChange={(e) => onFile(e.target.files?.[0] ?? null)} />;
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
    const [model, setModel] = useState('ahu');
    const [protocol, setProtocol] = useState('BACNET_IP');
    const [templateJSON, setTemplateJSON] = useState('');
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

    const applicable = preview !== null && (
        preview.kind === 'plan' ? canApply(preview.plan)
            : preview.kind === 'rename' ? preview.plan.update > 0 && preview.plan.invalid === 0
                : preview.plan.count > 0);

    async function onApply() {
        const destructive = source === 'delete';
        const ok = await confirmAction({
            title: t(destructive ? 'engineering.confirm.delete_title' : 'engineering.confirm.title'),
            description: t('engineering.confirm.description'),
            confirmLabel: t('engineering.apply'),
            destructive,
        });
        if (ok) await run(true);
    }

    async function loadDraft() {
        try {
            setTemplateJSON(JSON.stringify(await engineeringApi.draft(model, protocol), null, 2));
        } catch (e) {
            showApiError(e);
        }
    }

    async function saveTemplate() {
        try {
            const saved = await engineeringApi.saveTemplate(JSON.parse(templateJSON) as Template);
            showApiSuccess(t('engineering.template.saved', { key: saved.key }));
            setTemplate(saved.key);
            void qc.invalidateQueries({ queryKey: ['engineering', 'templates'] });
        } catch (e) {
            showApiError(e);
        }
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

    const gatewaySelect = (list = gateways.data ?? [], allowNone = true) => (
        <NativeSelect className="w-full" value={gatewayId} onChange={(e) => setGatewayId(e.target.value ? Number(e.target.value) : '')}>
            <option value="">{allowNone ? t('engineering.any_gateway') : '—'}</option>
            {list.map((g) => <option key={g.id} value={g.id}>{g.name} ({g.driver_type})</option>)}
        </NativeSelect>
    );

    const selectorFields = (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <Field label={t('engineering.sel.gateway')}>{gatewaySelect()}</Field>
            <Field label={t('engineering.sel.machine')}><Input value={selMachine} onChange={(e) => setSelMachine(e.target.value)} /></Field>
            <Field label={t('engineering.sel.template')}><Input value={selTemplate} onChange={(e) => setSelTemplate(e.target.value)} /></Field>
            <Field label={t('engineering.sel.role')}><Input value={selRole} onChange={(e) => setSelRole(e.target.value)} placeholder="supply_temp" /></Field>
            <Field label={t('engineering.sel.alias')}><Input value={selAlias} onChange={(e) => setSelAlias(e.target.value)} /></Field>
            <label className="flex items-center gap-2 self-end text-sm"><Checkbox checked={regex} onCheckedChange={setRegex} />{t('engineering.sel.regex')}</label>
        </div>
    );

    return (
        <div className="space-y-6">
            <PageHeader icon={Layers} title={t('engineering.title')} description={t('engineering.description')} />
            <Stepper step={step} />

            {step === 0 && (
                <div className="space-y-4">
                    <Tabs value={source} onValueChange={(v) => { setSource(v as Source); setPreview(null); }}>
                        <TabsList>
                            {(['template', 'ede', 'scan', 'haystack', 'rename', 'delete'] as Source[]).map((s) => (
                                <TabsTrigger key={s} value={s}>{t(`engineering.source.${s}`)}</TabsTrigger>
                            ))}
                        </TabsList>

                        <TabsContent value="template" className="space-y-4 pt-4">
                            <p className="text-sm text-muted-foreground">{t('engineering.template.help')}</p>
                            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                                <Field label={t('engineering.template.label')}>
                                    <NativeSelect className="w-full" value={template} onChange={(e) => setTemplate(e.target.value)}>
                                        <option value="">—</option>
                                        {(templates.data ?? []).map((tp) => <option key={tp.key} value={tp.key}>{tp.name} ({tp.key})</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={t('engineering.default_gateway')}>{gatewaySelect()}</Field>
                                <Field label={t('engineering.instances')}>
                                    <NativeSelect className="w-full" value={mode} onChange={(e) => setMode(e.target.value as 'sheet' | 'range')}>
                                        <option value="sheet">{t('engineering.mode.sheet')}</option>
                                        <option value="range">{t('engineering.mode.range')}</option>
                                    </NativeSelect>
                                </Field>
                            </div>
                            {mode === 'sheet' ? (
                                <Field label={t('engineering.sheet')} hint={t('engineering.sheet_hint')}>
                                    <FileInput accept=".csv,.xlsx,.txt" onFile={setSheet} />
                                </Field>
                            ) : (
                                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                                    <Field label={t('engineering.range.from')}><Input type="number" value={rangeFrom} onChange={(e) => setRangeFrom(Number(e.target.value))} /></Field>
                                    <Field label={t('engineering.range.to')}><Input type="number" value={rangeTo} onChange={(e) => setRangeTo(Number(e.target.value))} /></Field>
                                    <Field label={t('engineering.range.name')}><Input value={rangeName} onChange={(e) => setRangeName(e.target.value)} /></Field>
                                    <Field label={t('engineering.range.vars')} hint={t('engineering.range.vars_hint')}>
                                        <Textarea rows={3} value={rangeVars} onChange={(e) => setRangeVars(e.target.value)} className="font-mono text-xs" />
                                    </Field>
                                </div>
                            )}
                            <details className="rounded-md border p-3">
                                <summary className="cursor-pointer text-sm font-medium">{t('engineering.template.editor')}</summary>
                                <div className="mt-3 space-y-3">
                                    <div className="flex flex-wrap items-end gap-2">
                                        <Field label={t('engineering.template.model')}>
                                            <NativeSelect className="w-full" value={model} onChange={(e) => setModel(e.target.value)}>
                                                {MODELS.map((m) => <option key={m} value={m}>{m}</option>)}
                                            </NativeSelect>
                                        </Field>
                                        <Field label={t('engineering.template.protocol')}>
                                            <Input value={protocol} onChange={(e) => setProtocol(e.target.value.toUpperCase())} />
                                        </Field>
                                        <Button variant="outline" onClick={() => void loadDraft()}>{t('engineering.template.draft')}</Button>
                                        {templateJSON === '' && template && (
                                            <Button variant="ghost" onClick={() => {
                                                const tp = templates.data?.find((x) => x.key === template);
                                                if (tp) setTemplateJSON(JSON.stringify(tp, null, 2));
                                            }}>{t('engineering.template.edit')}</Button>
                                        )}
                                    </div>
                                    <Textarea rows={14} value={templateJSON} onChange={(e) => setTemplateJSON(e.target.value)} className="font-mono text-xs" />
                                    <Button disabled={!isAdmin || templateJSON === ''} onClick={() => void saveTemplate()}>{t('engineering.template.save')}</Button>
                                </div>
                            </details>
                        </TabsContent>

                        <TabsContent value="ede" className="space-y-4 pt-4">
                            <p className="text-sm text-muted-foreground">{t('engineering.ede.help')}</p>
                            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                                <Field label={t('engineering.bacnet_gateway')}>{gatewaySelect(bacnetGateways, false)}</Field>
                                <Field label={t('engineering.ede.main')}><FileInput accept=".csv,.txt" onFile={setEde} /></Field>
                                <Field label={t('engineering.ede.states')}><FileInput accept=".csv,.txt" onFile={setEdeStates} /></Field>
                                <Field label={t('engineering.ede.units')}><FileInput accept=".csv,.txt" onFile={setEdeUnits} /></Field>
                            </div>
                            <BacnetOptions {...{ machines, setMachines, recognize, setRecognize, alarms, setAlarms }} />
                        </TabsContent>

                        <TabsContent value="scan" className="space-y-4 pt-4">
                            <p className="text-sm text-muted-foreground">{t('engineering.scan.help')}</p>
                            <Field label={t('engineering.bacnet_gateway')}>{gatewaySelect(bacnetGateways, false)}</Field>
                            <BacnetOptions {...{ machines, setMachines, recognize, setRecognize, alarms, setAlarms }} />
                        </TabsContent>

                        <TabsContent value="haystack" className="space-y-4 pt-4">
                            <p className="text-sm text-muted-foreground">{t('engineering.haystack.help')}</p>
                            <div className="grid gap-3 sm:grid-cols-2">
                                <Field label={t('engineering.haystack.grid')}><FileInput accept=".zinc,.json,.txt" onFile={setGrid} /></Field>
                                <Field label={t('engineering.target_gateway')}>{gatewaySelect(gateways.data ?? [], false)}</Field>
                            </div>
                            <div className="flex flex-wrap items-end gap-2 border-t pt-4">
                                <Field label={t('engineering.haystack.filter')} hint={t('engineering.haystack.filter_hint')}>
                                    <Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="equip and ahu" className="min-w-64" />
                                </Field>
                                <Button variant="outline" onClick={() => void exportGrid('zinc')}><Download className="mr-1 size-4" />Zinc</Button>
                                <Button variant="outline" onClick={() => void exportGrid('json')}><Download className="mr-1 size-4" />JSON (Hayson)</Button>
                            </div>
                        </TabsContent>

                        <TabsContent value="rename" className="space-y-4 pt-4">
                            <p className="text-sm text-muted-foreground">{t('engineering.rename.help')}</p>
                            {selectorFields}
                            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                                <Field label={t('engineering.rename.field')}>
                                    <NativeSelect className="w-full" value={field} onChange={(e) => setField(e.target.value as 'alias' | 'machine')}>
                                        <option value="alias">{t('engineering.kind.tag')}</option>
                                        <option value="machine">{t('engineering.kind.machine')}</option>
                                    </NativeSelect>
                                </Field>
                                <Field label={t('engineering.rename.find')}><Input value={find} onChange={(e) => setFind(e.target.value)} /></Field>
                                <Field label={t('engineering.rename.replace')}><Input value={replace} onChange={(e) => setReplace(e.target.value)} /></Field>
                                <Field label={t('engineering.rename.add_markers')}><Input value={addMarkers} onChange={(e) => setAddMarkers(e.target.value)} placeholder="critical" /></Field>
                                <Field label={t('engineering.rename.remove_markers')}><Input value={removeMarkers} onChange={(e) => setRemoveMarkers(e.target.value)} /></Field>
                            </div>
                        </TabsContent>

                        <TabsContent value="delete" className="space-y-4 pt-4">
                            <p className="text-sm text-muted-foreground">{t('engineering.delete.help')}</p>
                            {selectorFields}
                            <label className="flex items-center gap-2 text-sm"><Checkbox checked={deleteMachines} onCheckedChange={setDeleteMachines} />{t('engineering.delete.machines')}</label>
                        </TabsContent>
                    </Tabs>
                    <Button disabled={busy} onClick={() => void run(false)}>{t('engineering.preview')}</Button>
                </div>
            )}

            {step === 1 && preview && (
                <div className="space-y-4">
                    {preview.kind === 'plan' && (
                        <label className="flex items-center gap-2 text-sm">
                            <Checkbox checked={onlyChanges} onCheckedChange={setOnlyChanges} />{t('engineering.only_changes')}
                        </label>
                    )}
                    {preview.kind === 'plan' && <PlanView plan={preview.plan} onlyChanges={onlyChanges} />}
                    {preview.kind === 'rename' && <RenameView plan={preview.plan} />}
                    {preview.kind === 'delete' && <DeleteView plan={preview.plan} />}
                    <div className="flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => setStep(0)}>{t('engineering.back')}</Button>
                        <Button variant="outline" disabled={busy} onClick={() => void run(false)}>{t('engineering.refresh')}</Button>
                        <Button disabled={busy || !isAdmin || !applicable} variant={source === 'delete' ? 'destructive' : 'default'}
                            onClick={() => void onApply()}>{t('engineering.apply')}</Button>
                    </div>
                    {!isAdmin && <p className="text-xs text-muted-foreground">{t('engineering.admin_only')}</p>}
                </div>
            )}

            {step === 2 && (
                <div className="space-y-4">
                    {preview?.kind === 'plan' && preview.plan.result && (
                        <p className="text-sm">{t('engineering.report.result', preview.plan.result)}</p>
                    )}
                    {preview?.kind === 'plan' && <PlanView plan={preview.plan} onlyChanges />}
                    {preview?.kind === 'rename' && <RenameView plan={preview.plan} />}
                    {preview?.kind === 'delete' && <p className="text-sm">{t('engineering.delete.done', { count: preview.plan.count })}</p>}
                    <h3 className="text-sm font-medium">{t('engineering.report.runs')}</h3>
                    <RunsTable runs={runs.data ?? []} />
                    <Button onClick={() => { setStep(0); setPreview(null); }}>{t('engineering.again')}</Button>
                </div>
            )}
        </div>
    );
}

function BacnetOptions(p: {
    machines: boolean; setMachines: (v: boolean) => void; recognize: boolean; setRecognize: (v: boolean) => void;
    alarms: boolean; setAlarms: (v: boolean) => void;
}) {
    const { t } = useTranslation();
    return (
        <div className="flex flex-wrap gap-4 text-sm">
            <label className="flex items-center gap-2"><Checkbox checked={p.machines} onCheckedChange={p.setMachines} />{t('engineering.bacnet.machines')}</label>
            <label className="flex items-center gap-2"><Checkbox checked={p.recognize} disabled={!p.machines} onCheckedChange={p.setRecognize} />{t('engineering.bacnet.recognize')}</label>
            <label className="flex items-center gap-2"><Checkbox checked={p.alarms} onCheckedChange={p.setAlarms} />{t('engineering.bacnet.alarms')}</label>
        </div>
    );
}
