// The engineer's recipe editor: the procedure as a tree (unit procedures,
// operations, phases) on the left, the element chosen on the right; the
// formula and the materials as tables. Read only for a version that is not a
// draft.
import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Boxes, ChevronRight, Cog, Hand, Layers, Plus, Trash2, Workflow } from '@/components/icons';

import type { Condition, EquipmentClass, FormulaParam, Material, Operation, Phase, Procedure, RecordField, UnitProcedure, Write } from '@/api/batch';
import { move, newOperation, newPhase, newUnitProcedure, keyOf, allPhaseKeys } from '@/lib/batch';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Checkbox } from '@/components/ui/checkbox';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { cn } from '@/lib/utils';

type Sel = { up: number; op?: number; ph?: number };

const OPS: Condition['op'][] = ['==', '!=', '>', '>=', '<', '<='];

export function ProcedureEditor({ value, onChange, classes, readOnly }: {
    value: Procedure; onChange: (p: Procedure) => void; classes: EquipmentClass[]; readOnly?: boolean;
}) {
    const { t } = useTranslation();
    const [sel, setSel] = useState<Sel | null>(value.unit_procedures.length ? { up: 0 } : null);
    const p = value;
    const setUPs = (ups: UnitProcedure[]) => onChange({ ...p, unit_procedures: ups });
    const setUP = (i: number, up: UnitProcedure) => setUPs(p.unit_procedures.map((x, j) => (j === i ? up : x)));
    const setOp = (i: number, k: number, op: Operation) => setUP(i, { ...p.unit_procedures[i], operations: p.unit_procedures[i].operations.map((x, j) => (j === k ? op : x)) });
    const setPh = (i: number, k: number, m: number, ph: Phase) => {
        const op = p.unit_procedures[i].operations[k];
        setOp(i, k, { ...op, phases: op.phases.map((x, j) => (j === m ? ph : x)) });
    };
    const addUP = () => {
        const up = newUnitProcedure(p, t('batch.editor.new_up'), classes[0]?.id ?? 0);
        setUPs([...p.unit_procedures, up]);
        setSel({ up: p.unit_procedures.length });
    };
    const curUP = sel ? p.unit_procedures[sel.up] : undefined;
    const curOp = sel?.op !== undefined ? curUP?.operations[sel.op] : undefined;
    const curPh = sel?.ph !== undefined ? curOp?.phases[sel.ph] : undefined;
    const tagKeys = classes.find((c) => c.id === curUP?.equipment_class_id)?.tag_keys ?? [];

    return (
        <div className="grid gap-4 lg:grid-cols-[minmax(16rem,22rem)_1fr]">
            <nav className="space-y-1 rounded-lg border p-2" aria-label={t('batch.editor.tree')}>
                {p.unit_procedures.map((up, i) => (
                    <div key={up.key + i}>
                        <TreeRow icon={Boxes} label={up.name} sub={classes.find((c) => c.id === up.equipment_class_id)?.name} parallel={up.parallel}
                            active={sel?.up === i && sel.op === undefined} onClick={() => setSel({ up: i })}
                            actions={!readOnly && <RowActions onUp={() => { setUPs(move(p.unit_procedures, i, -1)); setSel(null); }}
                                onDown={() => { setUPs(move(p.unit_procedures, i, 1)); setSel(null); }}
                                onDelete={() => { setUPs(p.unit_procedures.filter((_, j) => j !== i)); setSel(null); }} />} />
                        <div className="ml-4 border-l pl-2">
                            {up.operations.map((op, k) => (
                                <div key={op.key + k}>
                                    <TreeRow icon={Layers} label={op.name} parallel={op.parallel} active={sel?.up === i && sel.op === k && sel.ph === undefined}
                                        onClick={() => setSel({ up: i, op: k })}
                                        actions={!readOnly && <RowActions onUp={() => { setUP(i, { ...up, operations: move(up.operations, k, -1) }); setSel(null); }}
                                            onDown={() => { setUP(i, { ...up, operations: move(up.operations, k, 1) }); setSel(null); }}
                                            onDelete={() => { setUP(i, { ...up, operations: up.operations.filter((_, j) => j !== k) }); setSel({ up: i }); }} />} />
                                    <div className="ml-4 border-l pl-2">
                                        {op.phases.map((ph, m) => (
                                            <TreeRow key={ph.key + m} icon={ph.complete.mode === 'confirm' ? Hand : Cog} label={ph.name} sub={t(`batch.mode.${ph.complete.mode}`)}
                                                parallel={ph.parallel} active={sel?.up === i && sel.op === k && sel.ph === m} onClick={() => setSel({ up: i, op: k, ph: m })}
                                                actions={!readOnly && <RowActions onUp={() => { setOp(i, k, { ...op, phases: move(op.phases, m, -1) }); setSel(null); }}
                                                    onDown={() => { setOp(i, k, { ...op, phases: move(op.phases, m, 1) }); setSel(null); }}
                                                    onDelete={() => { setOp(i, k, { ...op, phases: op.phases.filter((_, j) => j !== m) }); setSel({ up: i, op: k }); }} />} />
                                        ))}
                                        {!readOnly && <AddRow label={t('batch.editor.add_phase')} onClick={() => {
                                            setOp(i, k, { ...op, phases: [...op.phases, newPhase(p, t('batch.editor.new_phase'))] });
                                            setSel({ up: i, op: k, ph: op.phases.length });
                                        }} />}
                                    </div>
                                </div>
                            ))}
                            {!readOnly && <AddRow label={t('batch.editor.add_op')} onClick={() => {
                                setUP(i, { ...up, operations: [...up.operations, newOperation(up, t('batch.editor.new_op'), p)] });
                                setSel({ up: i, op: up.operations.length });
                            }} />}
                        </div>
                    </div>
                ))}
                {!readOnly && <AddRow label={t('batch.editor.add_up')} onClick={addUP} disabled={classes.length === 0} />}
                {classes.length === 0 && <p className="p-2 text-xs text-muted-foreground">{t('batch.editor.no_classes')}</p>}
            </nav>
            <div className="min-w-0 rounded-lg border p-4">
                {!sel || !curUP ? <p className="text-sm text-muted-foreground">{t('batch.editor.pick')}</p>
                    : curPh && sel.op !== undefined && sel.ph !== undefined ? (
                        <PhaseForm ph={curPh} readOnly={readOnly} tagKeys={tagKeys} formula={p.formula} phaseKeys={allPhaseKeys(p)}
                            onChange={(x) => setPh(sel.up, sel.op ?? 0, sel.ph ?? 0, x)} />
                    ) : curOp && sel.op !== undefined ? (
                        <fieldset disabled={readOnly} className="grid gap-3 sm:grid-cols-2">
                            <legend className="mb-2 font-semibold">{t('batch.editor.operation')}</legend>
                            <Field label={t('batch.editor.name')}><Input value={curOp.name} onChange={(e) => setOp(sel.up, sel.op ?? 0, { ...curOp, name: e.target.value })} /></Field>
                            <Field label={t('batch.editor.key')}><Input value={curOp.key} className="font-mono" onChange={(e) => setOp(sel.up, sel.op ?? 0, { ...curOp, key: e.target.value })} /></Field>
                            <ParallelBox checked={!!curOp.parallel} onChange={(v) => setOp(sel.up, sel.op ?? 0, { ...curOp, parallel: v })} />
                        </fieldset>
                    ) : (
                        <fieldset disabled={readOnly} className="grid gap-3 sm:grid-cols-2">
                            <legend className="mb-2 font-semibold">{t('batch.editor.unit_procedure')}</legend>
                            <Field label={t('batch.editor.name')}><Input value={curUP.name} onChange={(e) => setUP(sel.up, { ...curUP, name: e.target.value })} /></Field>
                            <Field label={t('batch.editor.key')}><Input value={curUP.key} className="font-mono" onChange={(e) => setUP(sel.up, { ...curUP, key: e.target.value })} /></Field>
                            <Field label={t('batch.editor.class')}>
                                <NativeSelect className="w-full" value={curUP.equipment_class_id || ''} onChange={(e) => setUP(sel.up, { ...curUP, equipment_class_id: Number(e.target.value) })}>
                                    <option value="">—</option>
                                    {classes.map((c) => <option key={c.id} value={c.id}>{c.name} ({c.units.length})</option>)}
                                </NativeSelect>
                            </Field>
                            <ParallelBox checked={!!curUP.parallel} onChange={(v) => setUP(sel.up, { ...curUP, parallel: v })} />
                            <p className="text-xs text-muted-foreground sm:col-span-2">{t('batch.editor.class_help', { keys: tagKeys.join(', ') || '—' })}</p>
                        </fieldset>
                    )}
            </div>
        </div>
    );
}

function TreeRow({ icon: Icon, label, sub, parallel, active, onClick, actions }: {
    icon: typeof Boxes; label: string; sub?: string; parallel?: boolean; active: boolean; onClick: () => void; actions?: ReactNode;
}) {
    const { t } = useTranslation();
    return (
        <div className={cn('group flex items-center gap-1 rounded-md px-1', active ? 'bg-primary/10' : 'hover:bg-muted')}>
            <button type="button" className="flex min-w-0 flex-1 items-start gap-1.5 py-1.5 text-left text-sm" onClick={onClick} aria-current={active}>
                <Icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden />
                <span className="min-w-0 flex-1">
                    <span className="flex items-center gap-1">
                        <span className="truncate">{label}</span>
                        {parallel && <span className="shrink-0 rounded bg-status-info/15 px-1 text-xs text-status-info" title={t('batch.editor.parallel_help')}>∥</span>}
                    </span>
                    {sub && <span className="block truncate text-xs text-muted-foreground">{sub}</span>}
                </span>
            </button>
            {actions}
        </div>
    );
}

function RowActions({ onUp, onDown, onDelete }: { onUp: () => void; onDown: () => void; onDelete: () => void }) {
    const { t } = useTranslation();
    return (
        <span className="flex shrink-0 opacity-60 group-hover:opacity-100">
            <Button type="button" size="icon" variant="ghost" className="size-7" onClick={onUp} aria-label={t('batch.editor.move_up')}><ArrowUp className="size-4" /></Button>
            <Button type="button" size="icon" variant="ghost" className="size-7" onClick={onDown} aria-label={t('batch.editor.move_down')}><ArrowDown className="size-4" /></Button>
            <Button type="button" size="icon" variant="ghost" className="size-7" onClick={onDelete} aria-label={t('common.delete')}><Trash2 className="size-4" /></Button>
        </span>
    );
}

function AddRow({ label, onClick, disabled }: { label: string; onClick: () => void; disabled?: boolean }) {
    return (
        <button type="button" disabled={disabled} className="flex w-full items-center gap-1 rounded-md px-1 py-1.5 text-left text-xs text-primary hover:bg-primary/5 disabled:opacity-50" onClick={onClick}>
            <Plus className="size-4" />{label}
        </button>
    );
}

function ParallelBox({ checked, onChange }: { checked: boolean; onChange: (v: boolean) => void }) {
    const { t } = useTranslation();
    return (
        <label className="flex items-start gap-2 text-sm sm:col-span-2">
            <Checkbox checked={checked} onCheckedChange={(v) => onChange(v === true)} />
            <span>{t('batch.editor.parallel')}<span className="block text-xs text-muted-foreground">{t('batch.editor.parallel_help')}</span></span>
        </label>
    );
}

function PhaseForm({ ph, onChange, readOnly, tagKeys, formula, phaseKeys }: {
    ph: Phase; onChange: (p: Phase) => void; readOnly?: boolean; tagKeys: string[]; formula: FormulaParam[]; phaseKeys: string[];
}) {
    const { t } = useTranslation();
    const set = (x: Partial<Phase>) => onChange({ ...ph, ...x });
    const c = ph.complete;
    const [advanced, setAdvanced] = useState(false);
    return (
        <fieldset disabled={readOnly} className="space-y-4">
            <legend className="mb-2 flex items-center gap-2 font-semibold"><Workflow className="size-4" />{t('batch.editor.phase')}</legend>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('batch.editor.name')}><Input value={ph.name} onChange={(e) => set({ name: e.target.value })} /></Field>
                <Field label={t('batch.editor.key')}><Input value={ph.key} className="font-mono" onChange={(e) => set({ key: e.target.value })} /></Field>
                <ParallelBox checked={!!ph.parallel} onChange={(v) => set({ parallel: v })} />
                <Field label={t('batch.editor.instructions')}>
                    <Textarea rows={2} value={ph.instructions ?? ''} onChange={(e) => set({ instructions: e.target.value })} />
                </Field>
                <Field label={t('batch.editor.after')}>
                    <Input value={(ph.after ?? []).join(', ')} placeholder={t('batch.editor.after_auto')}
                        onChange={(e) => set({ after: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) })} list="phase-keys" />
                    <datalist id="phase-keys">{phaseKeys.filter((k) => k !== ph.key).map((k) => <option key={k} value={k} />)}</datalist>
                </Field>
            </div>
            <Block title={t('batch.editor.parameters')} help={t('batch.editor.parameters_help')}>
                <WritesEditor writes={ph.parameters ?? []} onChange={(w) => set({ parameters: w })} tagKeys={tagKeys} formula={formula} readOnly={readOnly} />
            </Block>
            <Block title={t('batch.editor.completion')}>
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('batch.editor.mode')}>
                        <NativeSelect className="w-full" value={c.mode} onChange={(e) => set({ complete: { mode: e.target.value as Phase['complete']['mode'] } })}>
                            {(['confirm', 'tag', 'timer', 'download'] as const).map((m) => <option key={m} value={m}>{t(`batch.mode.${m}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    {c.mode === 'confirm' && <Field label={t('batch.editor.prompt')}><Input value={c.prompt ?? ''} onChange={(e) => set({ complete: { ...c, prompt: e.target.value } })} /></Field>}
                    {c.mode === 'timer' && (
                        <Field label={t('batch.editor.seconds')}>
                            <div className="flex gap-2">
                                <Input inputMode="decimal" className="w-28" value={c.seconds ?? ''} disabled={!!c.seconds_param}
                                    onChange={(e) => set({ complete: { ...c, seconds: Number(e.target.value) || 0 } })} />
                                <NativeSelect className="w-full" value={c.seconds_param ?? ''} onChange={(e) => set({ complete: { ...c, seconds_param: e.target.value || undefined } })} aria-label={t('batch.editor.from_formula')}>
                                    <option value="">{t('batch.editor.fixed_value')}</option>
                                    {formula.filter((f) => f.type === 'number').map((f) => <option key={f.key} value={f.key}>= {f.name}</option>)}
                                </NativeSelect>
                            </div>
                        </Field>
                    )}
                    {c.mode === 'tag' && (
                        <div className="sm:col-span-2">
                            <ConditionEditor c={c.condition ?? { tag: tagKeys[0] ?? '', op: '==', value: '1' }} tagKeys={tagKeys} formula={formula}
                                onChange={(x) => set({ complete: { ...c, condition: x } })} />
                        </div>
                    )}
                    <Field label={t('batch.editor.timeout')}>
                        <Input inputMode="decimal" value={ph.timeout_s ?? ''} placeholder={t('batch.editor.none')} onChange={(e) => set({ timeout_s: Number(e.target.value) || undefined })} />
                    </Field>
                </div>
                {c.mode === 'confirm' && (
                    <div className="mt-3"><RecordEditor fields={ph.record ?? []} onChange={(r) => set({ record: r })} readOnly={readOnly} /></div>
                )}
            </Block>
            <Block title={t('batch.editor.condition')} help={t('batch.editor.condition_help')}>
                {ph.condition ? (
                    <div className="flex flex-wrap items-end gap-2">
                        <ConditionEditor c={ph.condition} tagKeys={tagKeys} formula={formula} onChange={(x) => set({ condition: x })} />
                        {!readOnly && <Button type="button" variant="ghost" size="sm" onClick={() => set({ condition: null })}>{t('common.delete')}</Button>}
                    </div>
                ) : !readOnly && (
                    <Button type="button" variant="outline" size="sm" onClick={() => set({ condition: { tag: tagKeys[0] ?? '', op: '>=', value: '' } })}><Plus className="mr-1 size-4" />{t('batch.editor.add_condition')}</Button>
                )}
            </Block>
            <button type="button" className="flex items-center gap-1 text-sm text-primary" onClick={() => setAdvanced(!advanced)} aria-expanded={advanced}>
                <ChevronRight className={cn('size-4 transition-transform', advanced && 'rotate-90')} />{t('batch.editor.advanced')}
            </button>
            {advanced && (['on_hold', 'on_restart', 'on_stop', 'on_abort'] as const).map((k) => (
                <Block key={k} title={t(`batch.editor.${k}`)}>
                    <WritesEditor writes={ph[k] ?? []} onChange={(w) => set({ [k]: w })} tagKeys={tagKeys} formula={formula} readOnly={readOnly} />
                </Block>
            ))}
        </fieldset>
    );
}

function Block({ title, help, children }: { title: string; help?: string; children: ReactNode }) {
    return (
        <div className="space-y-2 rounded-md border bg-muted/20 p-3">
            <div><div className="text-sm font-medium">{title}</div>{help && <div className="text-xs text-muted-foreground">{help}</div>}</div>
            {children}
        </div>
    );
}

function TagKeySelect({ value, tagKeys, onChange }: { value: string; tagKeys: string[]; onChange: (v: string) => void }) {
    const { t } = useTranslation();
    return (
        <NativeSelect value={value} onChange={(e) => onChange(e.target.value)} aria-label={t('batch.editor.tag')} className="w-40">
            <option value="">—</option>
            {tagKeys.map((k) => <option key={k} value={k}>{k}</option>)}
            {value && !tagKeys.includes(value) && <option value={value}>{value} ?</option>}
        </NativeSelect>
    );
}

function ValueInput({ value, formula, onChange }: { value: string; formula: FormulaParam[]; onChange: (v: string) => void }) {
    const { t } = useTranslation();
    const ref = value.startsWith('=') ? value.slice(1) : '';
    return (
        <div className="flex gap-1">
            <NativeSelect value={ref} onChange={(e) => onChange(e.target.value ? `=${e.target.value}` : '')} aria-label={t('batch.editor.from_formula')} className="w-40">
                <option value="">{t('batch.editor.fixed_value')}</option>
                {formula.map((f) => <option key={f.key} value={f.key}>= {f.name}</option>)}
            </NativeSelect>
            {!ref && <Input className="w-28" value={value} onChange={(e) => onChange(e.target.value)} aria-label={t('batch.value')} />}
        </div>
    );
}

export function WritesEditor({ writes, onChange, tagKeys, formula, readOnly }: {
    writes: Write[]; onChange: (w: Write[]) => void; tagKeys: string[]; formula: FormulaParam[]; readOnly?: boolean;
}) {
    const { t } = useTranslation();
    return (
        <div className="space-y-2">
            {writes.map((w, i) => (
                <div key={i} className="flex flex-wrap items-center gap-2">
                    <TagKeySelect value={w.tag ?? ''} tagKeys={tagKeys} onChange={(v) => onChange(writes.map((x, j) => (j === i ? { ...x, tag: v } : x)))} />
                    <span className="text-muted-foreground">←</span>
                    <ValueInput value={w.value} formula={formula} onChange={(v) => onChange(writes.map((x, j) => (j === i ? { ...x, value: v } : x)))} />
                    {!readOnly && <Button type="button" size="icon" variant="ghost" onClick={() => onChange(writes.filter((_, j) => j !== i))} aria-label={t('common.delete')}><Trash2 className="size-4" /></Button>}
                </div>
            ))}
            {!readOnly && <Button type="button" variant="outline" size="sm" onClick={() => onChange([...writes, { tag: tagKeys[0] ?? '', value: '' }])}><Plus className="mr-1 size-4" />{t('batch.editor.add_write')}</Button>}
        </div>
    );
}

function ConditionEditor({ c, onChange, tagKeys, formula }: { c: Condition; onChange: (c: Condition) => void; tagKeys: string[]; formula: FormulaParam[] }) {
    return (
        <div className="flex flex-wrap items-center gap-2">
            <TagKeySelect value={c.tag ?? ''} tagKeys={tagKeys} onChange={(v) => onChange({ ...c, tag: v })} />
            <NativeSelect value={c.op} onChange={(e) => onChange({ ...c, op: e.target.value as Condition['op'] })} className="w-20" aria-label="op">
                {OPS.map((o) => <option key={o} value={o}>{o}</option>)}
            </NativeSelect>
            <ValueInput value={c.value} formula={formula} onChange={(v) => onChange({ ...c, value: v })} />
        </div>
    );
}

function numOrNull(s: string): number | null {
    return s.trim() === '' || Number.isNaN(Number(s)) ? null : Number(s);
}

function RecordEditor({ fields, onChange, readOnly }: { fields: RecordField[]; onChange: (f: RecordField[]) => void; readOnly?: boolean }) {
    const { t } = useTranslation();
    const set = (i: number, x: Partial<RecordField>) => onChange(fields.map((f, j) => (j === i ? { ...f, ...x } : f)));
    return (
        <div className="space-y-2">
            <div className="text-sm font-medium">{t('batch.editor.record')}</div>
            {fields.map((f, i) => (
                <div key={i} className="flex flex-wrap items-center gap-2">
                    <Input className="w-40" value={f.name} placeholder={t('batch.editor.name')} onChange={(e) => set(i, { name: e.target.value })} />
                    <Input className="w-28 font-mono" value={f.key} placeholder={t('batch.editor.key')} onChange={(e) => set(i, { key: e.target.value })} />
                    <Input className="w-20" value={f.unit ?? ''} placeholder={t('batch.unit_of_measure')} onChange={(e) => set(i, { unit: e.target.value })} />
                    <Input className="w-20" inputMode="decimal" value={f.min ?? ''} placeholder="min" onChange={(e) => set(i, { min: numOrNull(e.target.value) })} />
                    <Input className="w-20" inputMode="decimal" value={f.max ?? ''} placeholder="max" onChange={(e) => set(i, { max: numOrNull(e.target.value) })} />
                    <label className="flex items-center gap-1 text-xs"><Checkbox checked={!!f.required} onCheckedChange={(v) => set(i, { required: v === true })} />{t('batch.editor.required')}</label>
                    {!readOnly && <Button type="button" size="icon" variant="ghost" onClick={() => onChange(fields.filter((_, j) => j !== i))} aria-label={t('common.delete')}><Trash2 className="size-4" /></Button>}
                </div>
            ))}
            {!readOnly && <Button type="button" variant="outline" size="sm" onClick={() => onChange([...fields, { key: keyOf('valore', fields.map((f) => f.key)), name: '', required: true }])}><Plus className="mr-1 size-4" />{t('batch.editor.add_record')}</Button>}
        </div>
    );
}

export function FormulaEditor({ value, onChange, readOnly }: { value: FormulaParam[]; onChange: (f: FormulaParam[]) => void; readOnly?: boolean }) {
    const { t } = useTranslation();
    const set = (i: number, x: Partial<FormulaParam>) => onChange(value.map((f, j) => (j === i ? { ...f, ...x } : f)));
    return (
        <fieldset disabled={readOnly} className="space-y-2">
            <div className="hidden grid-cols-[1.2fr_1fr_0.6fr_0.7fr_0.8fr_0.6fr_0.6fr_auto_auto] gap-2 px-1 text-xs text-muted-foreground lg:grid">
                <span>{t('batch.editor.name')}</span><span>{t('batch.editor.key')}</span><span>{t('batch.unit_of_measure')}</span><span>{t('batch.editor.type')}</span>
                <span>{t('batch.default')}</span><span>min</span><span>max</span><span>{t('batch.fixed')}</span><span />
            </div>
            {value.map((f, i) => (
                <div key={i} className="grid grid-cols-2 gap-2 rounded-md border p-2 lg:grid-cols-[1.2fr_1fr_0.6fr_0.7fr_0.8fr_0.6fr_0.6fr_auto_auto] lg:border-0 lg:p-0">
                    <Input value={f.name} aria-label={t('batch.editor.name')} onChange={(e) => set(i, { name: e.target.value })} />
                    <Input value={f.key} className="font-mono" aria-label={t('batch.editor.key')} onChange={(e) => set(i, { key: e.target.value })} />
                    <Input value={f.unit ?? ''} aria-label={t('batch.unit_of_measure')} onChange={(e) => set(i, { unit: e.target.value })} />
                    <NativeSelect className="w-full" value={f.type} aria-label={t('batch.editor.type')} onChange={(e) => set(i, { type: e.target.value as FormulaParam['type'] })}>
                        <option value="number">{t('batch.editor.number')}</option><option value="text">{t('batch.editor.text')}</option><option value="bool">{t('batch.editor.bool')}</option>
                    </NativeSelect>
                    <Input value={f.default} aria-label={t('batch.default')} onChange={(e) => set(i, { default: e.target.value })} />
                    <Input inputMode="decimal" value={f.min ?? ''} aria-label="min" disabled={f.type !== 'number' || readOnly} onChange={(e) => set(i, { min: numOrNull(e.target.value) })} />
                    <Input inputMode="decimal" value={f.max ?? ''} aria-label="max" disabled={f.type !== 'number' || readOnly} onChange={(e) => set(i, { max: numOrNull(e.target.value) })} />
                    <label className="flex items-center gap-1 text-xs"><Checkbox checked={!!f.fixed} onCheckedChange={(v) => set(i, { fixed: v === true })} /><span className="lg:sr-only">{t('batch.fixed')}</span></label>
                    {!readOnly && <Button type="button" size="icon" variant="ghost" onClick={() => onChange(value.filter((_, j) => j !== i))} aria-label={t('common.delete')}><Trash2 className="size-4" /></Button>}
                </div>
            ))}
            {!readOnly && <Button type="button" variant="outline" size="sm" onClick={() => onChange([...value, { key: keyOf('parametro', value.map((f) => f.key)), name: '', type: 'number', default: '0' }])}>
                <Plus className="mr-1 size-4" />{t('batch.editor.add_param')}</Button>}
        </fieldset>
    );
}

export function MaterialsEditor({ value, onChange, phaseKeys, readOnly }: { value: Material[]; onChange: (m: Material[]) => void; phaseKeys: string[]; readOnly?: boolean }) {
    const { t } = useTranslation();
    const set = (i: number, x: Partial<Material>) => onChange(value.map((m, j) => (j === i ? { ...m, ...x } : m)));
    return (
        <fieldset disabled={readOnly} className="space-y-2">
            {value.map((m, i) => (
                <div key={i} className="grid grid-cols-2 gap-2 rounded-md border p-2 md:grid-cols-4 xl:grid-cols-[1.2fr_1fr_1fr_0.8fr_0.7fr_0.6fr_1fr_0.6fr_auto]">
                    <Field label={t('batch.editor.name')}><Input value={m.name} onChange={(e) => set(i, { name: e.target.value })} /></Field>
                    <Field label={t('batch.editor.key')}><Input value={m.key} className="font-mono" onChange={(e) => set(i, { key: e.target.value })} /></Field>
                    <Field label={t('batch.article')}><Input value={m.article} onChange={(e) => set(i, { article: e.target.value })} /></Field>
                    <Field label={t('batch.direction_label')}>
                        <NativeSelect className="w-full" value={m.direction} onChange={(e) => set(i, { direction: e.target.value as Material['direction'] })}>
                            <option value="input">{t('batch.direction.input')}</option><option value="output">{t('batch.direction.output')}</option>
                        </NativeSelect>
                    </Field>
                    <Field label={t('batch.quantity')}><Input inputMode="decimal" value={m.quantity} onChange={(e) => set(i, { quantity: Number(e.target.value) || 0 })} /></Field>
                    <Field label={t('batch.unit_of_measure')}><Input value={m.uom} onChange={(e) => set(i, { uom: e.target.value })} /></Field>
                    <Field label={t('batch.phase')}>
                        <NativeSelect className="w-full" value={m.phase ?? ''} onChange={(e) => set(i, { phase: e.target.value || undefined })}>
                            <option value="">—</option>{phaseKeys.map((k) => <option key={k} value={k}>{k}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('batch.tolerance')}><Input inputMode="decimal" value={m.tolerance_pct ?? ''} onChange={(e) => set(i, { tolerance_pct: Number(e.target.value) || 0 })} /></Field>
                    {!readOnly && <Button type="button" size="icon" variant="ghost" className="self-end" onClick={() => onChange(value.filter((_, j) => j !== i))} aria-label={t('common.delete')}><Trash2 className="size-4" /></Button>}
                </div>
            ))}
            {!readOnly && <Button type="button" variant="outline" size="sm" onClick={() => onChange([...value, { key: keyOf('materiale', value.map((m) => m.key)), name: '', article: '', direction: 'input', quantity: 0, uom: 'kg' }])}>
                <Plus className="mr-1 size-4" />{t('batch.editor.add_material')}</Button>}
        </fieldset>
    );
}

