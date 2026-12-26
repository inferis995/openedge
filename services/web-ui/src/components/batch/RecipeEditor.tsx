// The engineer's recipe editor, for a draft: the procedure as a tree (unit
// procedures, operations, phases) on the left, the element chosen on the
// right; the formula and the materials as tables.
import { useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, ChevronRight, Plus, Trash2, X } from '@/components/icons';

import type { Condition, EquipmentClass, FormulaParam, Material, Operation, Phase, Procedure, RecordField, UnitProcedure, Write } from '@/api/batch';
import { move, newOperation, newPhase, newUnitProcedure, keyOf } from '@/lib/batch';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { cn } from '@/lib/utils';
import { NumInput, ValueText } from './NumInput';

type Sel = { up: number; op?: number; ph?: number };

const OPS: Record<Condition['op'], string> = { '==': '=', '!=': '≠', '>': '>', '>=': '≥', '<': '<', '<=': '≤' };

export function ProcedureEditor({ value, onChange, classes }: {
    value: Procedure; onChange: (p: Procedure) => void; classes: EquipmentClass[];
}) {
    const { t } = useTranslation();
    const [sel, setSel] = useState<Sel | null>(value.unit_procedures.length ? { up: 0 } : null);
    const form = useRef<HTMLDivElement>(null);
    const p = value;
    const setUPs = (ups: UnitProcedure[]) => onChange({ ...p, unit_procedures: ups });
    const setUP = (i: number, up: UnitProcedure) => setUPs(p.unit_procedures.map((x, j) => (j === i ? up : x)));
    const setOp = (i: number, k: number, op: Operation) => setUP(i, { ...p.unit_procedures[i], operations: p.unit_procedures[i].operations.map((x, j) => (j === k ? op : x)) });
    const setPh = (i: number, k: number, m: number, ph: Phase) => {
        const op = p.unit_procedures[i].operations[k];
        setOp(i, k, { ...op, phases: op.phases.map((x, j) => (j === m ? ph : x)) });
    };
    /** Chooses an element; where the form is under the tree (a phone), brings it in sight. */
    const pick = (s: Sel) => {
        setSel(s);
        if (window.innerWidth < 1024) requestAnimationFrame(() => form.current?.scrollIntoView?.({ behavior: 'smooth', block: 'start' }));
    };
    const addUP = () => {
        const up = newUnitProcedure(p, t('batch.editor.new_up'), classes[0]?.id ?? 0);
        setUPs([...p.unit_procedures, up]);
        pick({ up: p.unit_procedures.length });
    };
    const curUP = sel ? p.unit_procedures[sel.up] : undefined;
    const curOp = sel?.op !== undefined ? curUP?.operations[sel.op] : undefined;
    const curPh = sel?.ph !== undefined ? curOp?.phases[sel.ph] : undefined;
    const tagKeys = classes.find((c) => c.id === curUP?.equipment_class_id)?.tag_keys ?? [];

    const editor = () => {
        if (!sel || !curUP) return <p className="text-sm text-muted-foreground">{t(p.unit_procedures.length ? 'batch.editor.pick' : 'batch.editor.empty')}</p>;
        const { up: i, op: k, ph: m } = sel;
        if (curOp && curPh && k !== undefined && m !== undefined) {
            return (
                <>
                    <ElementHead title={t('batch.editor.phase')} at={m} of={curOp.phases.length}
                        onMove={(d) => { setOp(i, k, { ...curOp, phases: move(curOp.phases, m, d) }); setSel({ up: i, op: k, ph: m + d }); }}
                        onDelete={() => { setOp(i, k, { ...curOp, phases: curOp.phases.filter((_, j) => j !== m) }); setSel({ up: i, op: k }); }} />
                    <PhaseForm ph={curPh} first={m === 0} tagKeys={tagKeys} formula={p.formula} phases={phasesOf(p)} onChange={(x) => setPh(i, k, m, x)} />
                </>
            );
        }
        if (curOp && k !== undefined) {
            return (
                <>
                    <ElementHead title={t('batch.editor.operation')} at={k} of={curUP.operations.length}
                        onMove={(d) => { setUP(i, { ...curUP, operations: move(curUP.operations, k, d) }); setSel({ up: i, op: k + d }); }}
                        onDelete={() => { setUP(i, { ...curUP, operations: curUP.operations.filter((_, j) => j !== k) }); setSel({ up: i }); }} />
                    <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_14rem]">
                        <NameKey name={curOp.name} id={curOp.key} onChange={(x) => setOp(i, k, { ...curOp, ...x })} />
                        <ParallelBox first={k === 0} checked={!!curOp.parallel} onChange={(v) => setOp(i, k, { ...curOp, parallel: v })} />
                    </div>
                </>
            );
        }
        return (
            <>
                <ElementHead title={t('batch.editor.unit_procedure')} at={i} of={p.unit_procedures.length}
                    onMove={(d) => { setUPs(move(p.unit_procedures, i, d)); setSel({ up: i + d }); }}
                    onDelete={() => { setUPs(p.unit_procedures.filter((_, j) => j !== i)); setSel(null); }} />
                <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_14rem]">
                    <NameKey name={curUP.name} id={curUP.key} onChange={(x) => setUP(i, { ...curUP, ...x })} />
                    <Field label={t('batch.editor.class')} className="sm:col-span-2" hint={t('batch.editor.class_help', { keys: tagKeys.join(', ') || '–' })}>
                        <NativeSelect className="w-full" value={curUP.equipment_class_id || ''} onChange={(e) => setUP(i, { ...curUP, equipment_class_id: Number(e.target.value) })}>
                            <option value="">{t('batch.editor.pick_class')}</option>
                            {classes.map((c) => <option key={c.id} value={c.id}>{c.name} ({t('batch.editor.units_of', { count: c.units.length })})</option>)}
                        </NativeSelect>
                    </Field>
                    <ParallelBox first={i === 0} checked={!!curUP.parallel} onChange={(v) => setUP(i, { ...curUP, parallel: v })} />
                </div>
            </>
        );
    };

    return (
        <div className="rounded-lg border bg-card max-lg:divide-y lg:grid lg:grid-cols-[20rem_minmax(0,1fr)] lg:divide-x">
            <nav className="p-2" aria-label={t('batch.editor.tree')}>
                {p.unit_procedures.map((up, i) => (
                    <div key={up.key + i} className="border-b pb-2 mb-2">
                        <TreeRow label={up.name} strong sub={classes.find((c) => c.id === up.equipment_class_id)?.name ?? (up.equipment_class_id && classes.length === 0 ? undefined : t('batch.editor.pick_class'))} parallel={i > 0 && up.parallel}
                            active={sel?.up === i && sel.op === undefined} onClick={() => pick({ up: i })} />
                        <div className="ml-3 border-l pl-1">
                            {up.operations.map((op, k) => (
                                <div key={op.key + k}>
                                    <TreeRow label={op.name} parallel={k > 0 && op.parallel} active={sel?.up === i && sel.op === k && sel.ph === undefined} onClick={() => pick({ up: i, op: k })} />
                                    <div className="ml-3 border-l pl-1">
                                        {op.phases.map((ph, m) => (
                                            <TreeRow key={ph.key + m} label={ph.name} parallel={m > 0 && ph.parallel} active={sel?.up === i && sel.op === k && sel.ph === m} onClick={() => pick({ up: i, op: k, ph: m })} />
                                        ))}
                                        <AddRow label={t('batch.editor.add_phase')} onClick={() => {
                                            setOp(i, k, { ...op, phases: [...op.phases, newPhase(p, t('batch.editor.new_phase'))] });
                                            pick({ up: i, op: k, ph: op.phases.length });
                                        }} />
                                    </div>
                                </div>
                            ))}
                            <AddRow label={t('batch.editor.add_op')} onClick={() => {
                                setUP(i, { ...up, operations: [...up.operations, newOperation(up, t('batch.editor.new_op'), p)] });
                                pick({ up: i, op: up.operations.length });
                            }} />
                        </div>
                    </div>
                ))}
                <AddRow label={t('batch.editor.add_up')} onClick={addUP} disabled={classes.length === 0} />
                {classes.length === 0 && <p className="p-2 text-sm text-muted-foreground">{t('batch.editor.no_classes')}</p>}
            </nav>
            <div ref={form} className="min-w-0 scroll-mt-20 p-4 sm:p-5">{editor()}</div>
        </div>
    );
}

const phasesOf = (p: Procedure) => p.unit_procedures.flatMap((u) => u.operations.flatMap((o) => o.phases.map((x) => ({ key: x.key, name: x.name }))));

function TreeRow({ label, sub, parallel, strong, active, onClick }: { label: string; sub?: string; parallel?: boolean; strong?: boolean; active: boolean; onClick: () => void }) {
    const { t } = useTranslation();
    return (
        <button type="button" onClick={onClick} aria-current={active || undefined}
            className={cn('block w-full rounded-md px-2 py-1.5 text-left text-sm max-sm:min-h-11', strong && 'font-semibold', active ? 'bg-primary/10 text-primary' : 'hover:bg-accent')}>
            <span className="block truncate">{label || '–'}</span>
            {(sub || parallel) && <span className="block truncate text-xs font-normal text-muted-foreground">{[sub, parallel && t('batch.editor.parallel_short')].filter(Boolean).join(', ')}</span>}
        </button>
    );
}

function AddRow({ label, onClick, disabled }: { label: string; onClick: () => void; disabled?: boolean }) {
    return (
        <button type="button" disabled={disabled} onClick={onClick}
            className="flex w-full items-center gap-1.5 rounded-md px-2 py-1.5 text-left text-xs font-medium text-muted-foreground hover:bg-accent hover:text-foreground disabled:pointer-events-none disabled:opacity-50 max-sm:min-h-11">
            <Plus className="size-4" aria-hidden />{label}
        </button>
    );
}

/** Which kind of element is open, its place among its own, and the way out. */
function ElementHead({ title, at, of, onMove, onDelete }: { title: string; at: number; of: number; onMove: (dir: -1 | 1) => void; onDelete: () => void }) {
    const { t } = useTranslation();
    return (
        <div className="mb-4 flex items-center justify-between gap-3">
            <h3 className="text-base font-semibold">{title}</h3>
            <div className="flex">
                <IconButton size="sm" icon={ArrowUp} label={t('batch.editor.move_up')} disabled={at === 0} onClick={() => onMove(-1)} />
                <IconButton size="sm" icon={ArrowDown} label={t('batch.editor.move_down')} disabled={at === of - 1} onClick={() => onMove(1)} />
                <IconButton size="sm" icon={Trash2} label={t('common.delete')} onClick={onDelete} />
            </div>
        </div>
    );
}

function NameKey({ name, id, onChange }: { name: string; id: string; onChange: (x: { name?: string; key?: string }) => void }) {
    const { t } = useTranslation();
    return (
        <>
            <Field label={t('batch.editor.name')}><Input value={name} onChange={(e) => onChange({ name: e.target.value })} /></Field>
            <Field label={t('batch.editor.key')}><Input value={id} className="font-mono" onChange={(e) => onChange({ key: e.target.value })} /></Field>
        </>
    );
}

function ParallelBox({ first, checked, onChange }: { first: boolean; checked: boolean; onChange: (v: boolean) => void }) {
    const { t } = useTranslation();
    if (first && !checked) return null; // nothing comes before it
    return (
        <label className="flex items-center gap-2 text-sm sm:col-span-2">
            <Checkbox checked={checked} onCheckedChange={(v) => onChange(v === true)} />{t('batch.editor.parallel')}
        </label>
    );
}

function PhaseForm({ ph, first, onChange, tagKeys, formula, phases }: {
    ph: Phase; first: boolean; onChange: (p: Phase) => void; tagKeys: string[]; formula: FormulaParam[]; phases: { key: string; name: string }[];
}) {
    const { t } = useTranslation();
    const set = (x: Partial<Phase>) => onChange({ ...ph, ...x });
    const c = ph.complete;
    const reactions = ['on_hold', 'on_restart', 'on_stop', 'on_abort'] as const;
    const [advanced, setAdvanced] = useState(false);
    return (
        <div className="divide-y *:py-5 *:first:pt-0 *:last:pb-0">
            <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_14rem]">
                <NameKey name={ph.name} id={ph.key} onChange={set} />
                <Field label={t('batch.editor.instructions')} className="sm:col-span-2">
                    <Textarea rows={2} value={ph.instructions ?? ''} onChange={(e) => set({ instructions: e.target.value })} />
                </Field>
                <ParallelBox first={first} checked={!!ph.parallel} onChange={(v) => set({ parallel: v })} />
            </div>

            <Block title={t('batch.editor.start')}>
                <AfterPhases value={ph.after ?? []} phases={phases.filter((x) => x.key !== ph.key)} onChange={(v) => set({ after: v })} />
                <div className="space-y-1.5">
                    <p className="text-sm font-medium">{t('batch.editor.condition')}</p>
                    {ph.condition ? (
                        <div className="flex items-start gap-2">
                            <ConditionEditor c={ph.condition} tagKeys={tagKeys} formula={formula} onChange={(x) => set({ condition: x })} />
                            <IconButton icon={Trash2} label={t('common.delete')} onClick={() => set({ condition: null })} />
                        </div>
                    ) : (
                        <AddButton label={t('batch.editor.add_condition')} onClick={() => set({ condition: { tag: tagKeys[0] ?? '', op: '>=', value: '' } })} />
                    )}
                </div>
                <div className="space-y-1.5">
                    <p className="text-sm font-medium">{t('batch.editor.parameters')}</p>
                    <WritesEditor writes={ph.parameters ?? []} onChange={(w) => set({ parameters: w })} tagKeys={tagKeys} formula={formula} />
                </div>
            </Block>

            <Block title={t('batch.editor.completion')}>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('batch.editor.mode')}>
                        <NativeSelect className="w-full" value={c.mode} onChange={(e) => set({ complete: { mode: e.target.value as Phase['complete']['mode'] } })}>
                            {(['confirm', 'tag', 'timer', 'download'] as const).map((m) => <option key={m} value={m}>{t(`batch.mode.${m}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={<>{t('batch.editor.timeout')}<span className="font-normal text-muted-foreground"> (s)</span></>} hint={t('batch.editor.timeout_hint')}>
                        <NumInput value={ph.timeout_s} placeholder={t('batch.editor.none')} onChange={(v) => set({ timeout_s: v ?? undefined })} />
                    </Field>
                    {c.mode === 'confirm' && <Field label={t('batch.editor.prompt')} className="sm:col-span-2"><Input value={c.prompt ?? ''} onChange={(e) => set({ complete: { ...c, prompt: e.target.value } })} /></Field>}
                    {c.mode === 'timer' && (
                        <div className="space-y-1.5 sm:col-span-2">
                            <p className="text-sm font-medium">{t('batch.editor.seconds')}</p>
                            <div className="flex flex-wrap gap-2">
                                <NativeSelect className="w-64 max-sm:w-full" value={c.seconds_param ?? ''} onChange={(e) => set({ complete: { ...c, seconds_param: e.target.value || undefined } })} aria-label={t('batch.editor.from_formula')}>
                                    <option value="">{t('batch.editor.fixed_value')}</option>
                                    <optgroup label={t('batch.editor.from_formula')}>
                                        {formula.filter((f) => f.type === 'number').map((f) => <option key={f.key} value={f.key}>{f.name || f.key}</option>)}
                                    </optgroup>
                                </NativeSelect>
                                {!c.seconds_param && <NumInput className="w-28" value={c.seconds} aria-label={t('batch.editor.seconds')} onChange={(v) => set({ complete: { ...c, seconds: v ?? 0 } })} />}
                            </div>
                        </div>
                    )}
                    {c.mode === 'tag' && (
                        <div className="space-y-1.5 sm:col-span-2">
                            <p className="text-sm font-medium">{t('batch.editor.until')}</p>
                            <ConditionEditor c={c.condition ?? { tag: tagKeys[0] ?? '', op: '==', value: '1' }} tagKeys={tagKeys} formula={formula}
                                onChange={(x) => set({ complete: { ...c, condition: x } })} />
                        </div>
                    )}
                </div>
                {c.mode === 'confirm' && <RecordEditor fields={ph.record ?? []} onChange={(r) => set({ record: r })} />}
            </Block>

            <div>
                <button type="button" className="flex items-center gap-1.5 text-sm font-semibold" onClick={() => setAdvanced(!advanced)} aria-expanded={advanced}>
                    <ChevronRight className={cn('size-4 transition-transform', advanced && 'rotate-90')} aria-hidden />{t('batch.editor.advanced')}
                    {!advanced && reactions.some((k) => ph[k]?.length) && <span className="font-normal text-muted-foreground">({t('batch.editor.set')})</span>}
                </button>
                {advanced && (
                    <div className="mt-4 space-y-5">
                        {reactions.map((k) => (
                            <div key={k} className="space-y-1.5">
                                <p className="text-sm font-medium">{t(`batch.editor.${k}`)}</p>
                                <WritesEditor writes={ph[k] ?? []} onChange={(w) => set({ [k]: w })} tagKeys={tagKeys} formula={formula} />
                            </div>
                        ))}
                    </div>
                )}
            </div>
        </div>
    );
}

/** The phases this one waits for: none is the order of the procedure. */
function AfterPhases({ value, phases, onChange }: { value: string[]; phases: { key: string; name: string }[]; onChange: (v: string[]) => void }) {
    const { t } = useTranslation();
    return (
        <Field label={t('batch.editor.after')}>
            <div className="flex flex-wrap items-center gap-2">
                {value.map((k) => {
                    const name = phases.find((x) => x.key === k)?.name || k;
                    return (
                        <span key={k} className="inline-flex h-9 items-center gap-1 rounded-md border pl-3 text-sm">
                            {name}<IconButton size="sm" icon={X} label={t('batch.editor.after_remove', { phase: name })} onClick={() => onChange(value.filter((x) => x !== k))} />
                        </span>
                    );
                })}
                <NativeSelect className="w-64 max-sm:w-full" value="" aria-label={t('batch.editor.after')} onChange={(e) => { if (e.target.value) onChange([...value, e.target.value]); }}>
                    <option value="">{t(value.length ? 'batch.editor.after_add' : 'batch.editor.after_auto')}</option>
                    {phases.filter((x) => !value.includes(x.key)).map((x) => <option key={x.key} value={x.key}>{x.name || x.key}</option>)}
                </NativeSelect>
            </div>
        </Field>
    );
}

function Block({ title, children }: { title: string; children: ReactNode }) {
    return <section className="space-y-4"><h4 className="text-sm font-semibold">{title}</h4>{children}</section>;
}

const AddButton = ({ label, onClick }: { label: string; onClick: () => void }) => (
    <Button type="button" variant="outline" size="sm" className="max-sm:h-11" onClick={onClick}><Plus className="size-4" />{label}</Button>
);

function TagKeySelect({ value, tagKeys, onChange }: { value: string; tagKeys: string[]; onChange: (v: string) => void }) {
    const { t } = useTranslation();
    return (
        <NativeSelect value={value} onChange={(e) => onChange(e.target.value)} aria-label={t('batch.editor.tag')} className="w-40 font-mono max-sm:flex-1">
            <option value="">–</option>
            {tagKeys.map((k) => <option key={k} value={k}>{k}</option>)}
            {value && !tagKeys.includes(value) && <option value={value}>{value} ?</option>}
        </NativeSelect>
    );
}

/** A value written here, or taken from the formula ("=key" in the recipe). */
function ValueInput({ value, formula, onChange }: { value: string; formula: FormulaParam[]; onChange: (v: string) => void }) {
    const { t } = useTranslation();
    const ref = value.startsWith('=') ? value.slice(1) : '';
    return (
        <>
            <NativeSelect value={ref} onChange={(e) => onChange(e.target.value ? `=${e.target.value}` : '')} aria-label={t('batch.editor.from_formula')} className="w-52 max-sm:flex-1">
                <option value="">{t('batch.editor.fixed_value')}</option>
                <optgroup label={t('batch.editor.from_formula')}>
                    {formula.map((f) => <option key={f.key} value={f.key}>{f.name || f.key}</option>)}
                </optgroup>
            </NativeSelect>
            {!ref && <ValueText className="w-28" value={value} onChange={onChange} aria-label={t('batch.value')} />}
        </>
    );
}

function WritesEditor({ writes, onChange, tagKeys, formula }: { writes: Write[]; onChange: (w: Write[]) => void; tagKeys: string[]; formula: FormulaParam[] }) {
    const { t } = useTranslation();
    const set = (i: number, x: Partial<Write>) => onChange(writes.map((w, j) => (j === i ? { ...w, ...x } : w)));
    return (
        <div className="space-y-2">
            {writes.map((w, i) => (
                <div key={i} className="flex items-start gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <TagKeySelect value={w.tag ?? ''} tagKeys={tagKeys} onChange={(v) => set(i, { tag: v })} />
                        <span aria-hidden className="text-muted-foreground">=</span>
                        <ValueInput value={w.value} formula={formula} onChange={(v) => set(i, { value: v })} />
                    </div>
                    <IconButton icon={Trash2} label={t('common.delete')} onClick={() => onChange(writes.filter((_, j) => j !== i))} />
                </div>
            ))}
            <AddButton label={t('batch.editor.add_write')} onClick={() => onChange([...writes, { tag: tagKeys[0] ?? '', value: '' }])} />
        </div>
    );
}

function ConditionEditor({ c, onChange, tagKeys, formula }: { c: Condition; onChange: (c: Condition) => void; tagKeys: string[]; formula: FormulaParam[] }) {
    const { t } = useTranslation();
    return (
        <div className="flex min-w-0 flex-wrap items-center gap-2">
            <TagKeySelect value={c.tag ?? ''} tagKeys={tagKeys} onChange={(v) => onChange({ ...c, tag: v })} />
            <NativeSelect value={c.op} onChange={(e) => onChange({ ...c, op: e.target.value as Condition['op'] })} className="w-20" aria-label={t('batch.editor.compare')}>
                {Object.entries(OPS).map(([o, sign]) => <option key={o} value={o}>{sign}</option>)}
            </NativeSelect>
            <ValueInput value={c.value} formula={formula} onChange={(v) => onChange({ ...c, value: v })} />
        </div>
    );
}

/** A table of fields: in a phone's card the name of the row takes a whole line, the other controls the room next to their label. */
const EDIT_BOX = 'rounded-lg border bg-card max-sm:border-0 max-sm:bg-transparent [&_td]:px-1.5 [&_td]:py-1.5 [&_td:first-child]:pl-3 [&_th]:px-2 [&_th:first-child]:pl-3 max-sm:[&_input:not([type=checkbox])]:w-48 max-sm:[&_select]:w-48 max-sm:[&_td:first-child]:flex-wrap max-sm:[&_td:first-child]:gap-y-1! max-sm:[&_td:first-child_input]:w-full';

function DeleteCell({ onClick }: { onClick: () => void }) {
    const { t } = useTranslation();
    return <TableCell className="w-10"><IconButton icon={Trash2} label={t('common.delete')} onClick={onClick} /></TableCell>;
}

function RecordEditor({ fields, onChange }: { fields: RecordField[]; onChange: (f: RecordField[]) => void }) {
    const { t } = useTranslation();
    const set = (i: number, x: Partial<RecordField>) => onChange(fields.map((f, j) => (j === i ? { ...f, ...x } : f)));
    return (
        <div className="space-y-2">
            <p className="text-sm font-medium">{t('batch.editor.record')}</p>
            {fields.length > 0 && (
                <div className={EDIT_BOX}>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('batch.editor.name')}</TableHead><TableHead>{t('batch.editor.key')}</TableHead><TableHead>{t('batch.unit_of_measure')}</TableHead>
                            <TableHead>{t('batch.editor.min')}</TableHead><TableHead>{t('batch.editor.max')}</TableHead><TableHead>{t('batch.editor.required')}</TableHead><TableHead />
                        </TableRow></TableHeader>
                        <TableBody>
                            {fields.map((f, i) => (
                                <TableRow key={i} className="hover:bg-transparent">
                                    <TableCell><Input className="sm:min-w-44" value={f.name} aria-label={t('batch.editor.name')} onChange={(e) => set(i, { name: e.target.value })} /></TableCell>
                                    <TableCell><Input className="font-mono sm:w-32" value={f.key} aria-label={t('batch.editor.key')} onChange={(e) => set(i, { key: e.target.value })} /></TableCell>
                                    <TableCell><Input className="sm:w-20" value={f.unit ?? ''} aria-label={t('batch.unit_of_measure')} onChange={(e) => set(i, { unit: e.target.value })} /></TableCell>
                                    <TableCell><NumInput className="sm:w-20" value={f.min} aria-label={t('batch.editor.min')} onChange={(v) => set(i, { min: v })} /></TableCell>
                                    <TableCell><NumInput className="sm:w-20" value={f.max} aria-label={t('batch.editor.max')} onChange={(v) => set(i, { max: v })} /></TableCell>
                                    <TableCell className="sm:pl-4"><Checkbox checked={!!f.required} aria-label={t('batch.editor.required')} onCheckedChange={(v) => set(i, { required: v === true })} /></TableCell>
                                    <DeleteCell onClick={() => onChange(fields.filter((_, j) => j !== i))} />
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}
            <AddButton label={t('batch.editor.add_record')} onClick={() => onChange([...fields, { key: keyOf('valore', fields.map((f) => f.key)), name: '', required: true }])} />
        </div>
    );
}

export function FormulaEditor({ value, onChange }: { value: FormulaParam[]; onChange: (f: FormulaParam[]) => void }) {
    const { t } = useTranslation();
    const set = (i: number, x: Partial<FormulaParam>) => onChange(value.map((f, j) => (j === i ? { ...f, ...x } : f)));
    return (
        <div className="space-y-3">
            {value.length > 0 && (
                <div className={EDIT_BOX}>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('batch.editor.name')}</TableHead><TableHead>{t('batch.editor.key')}</TableHead><TableHead>{t('batch.editor.type')}</TableHead>
                            <TableHead>{t('batch.default')}</TableHead><TableHead>{t('batch.unit_of_measure')}</TableHead><TableHead>{t('batch.editor.min')}</TableHead><TableHead>{t('batch.editor.max')}</TableHead>
                            <TableHead>{t('batch.fixed')}</TableHead><TableHead />
                        </TableRow></TableHeader>
                        <TableBody>
                            {value.map((f, i) => (
                                <TableRow key={i} className="hover:bg-transparent">
                                    <TableCell className="sm:w-full"><Input className="sm:min-w-56" value={f.name} aria-label={t('batch.editor.name')} onChange={(e) => set(i, { name: e.target.value })} /></TableCell>
                                    <TableCell><Input value={f.key} className="font-mono sm:w-36" aria-label={t('batch.editor.key')} onChange={(e) => set(i, { key: e.target.value })} /></TableCell>
                                    <TableCell>
                                        <NativeSelect className="sm:w-28" value={f.type} aria-label={t('batch.editor.type')} onChange={(e) => set(i, { type: e.target.value as FormulaParam['type'] })}>
                                            <option value="number">{t('batch.editor.number')}</option><option value="text">{t('batch.editor.text')}</option><option value="bool">{t('batch.editor.bool')}</option>
                                        </NativeSelect>
                                    </TableCell>
                                    <TableCell>{f.type === 'number'
                                        ? <ValueText className="sm:w-28" inputMode="decimal" value={f.default} aria-label={t('batch.default')} onChange={(v) => set(i, { default: v })} />
                                        : <Input className="sm:w-28" value={f.default} aria-label={t('batch.default')} onChange={(e) => set(i, { default: e.target.value })} />}</TableCell>
                                    <TableCell><Input className="sm:w-24" value={f.unit ?? ''} aria-label={t('batch.unit_of_measure')} onChange={(e) => set(i, { unit: e.target.value })} /></TableCell>
                                    <TableCell><NumInput className="sm:w-20" value={f.min} aria-label={t('batch.editor.min')} disabled={f.type !== 'number'} onChange={(v) => set(i, { min: v })} /></TableCell>
                                    <TableCell><NumInput className="sm:w-20" value={f.max} aria-label={t('batch.editor.max')} disabled={f.type !== 'number'} onChange={(v) => set(i, { max: v })} /></TableCell>
                                    <TableCell><Checkbox checked={!!f.fixed} aria-label={t('batch.fixed')} onCheckedChange={(v) => set(i, { fixed: v === true })} /></TableCell>
                                    <DeleteCell onClick={() => onChange(value.filter((_, j) => j !== i))} />
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}
            <AddButton label={t('batch.editor.add_param')} onClick={() => onChange([...value, { key: keyOf('parametro', value.map((f) => f.key)), name: '', type: 'number', default: '0' }])} />
        </div>
    );
}

export function MaterialsEditor({ value, onChange, phases }: { value: Material[]; onChange: (m: Material[]) => void; phases: { key: string; name: string }[] }) {
    const { t } = useTranslation();
    const set = (i: number, x: Partial<Material>) => onChange(value.map((m, j) => (j === i ? { ...m, ...x } : m)));
    return (
        <div className="space-y-3">
            {value.length > 0 && (
                <div className={EDIT_BOX}>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('batch.editor.name')}</TableHead><TableHead>{t('batch.editor.key')}</TableHead><TableHead>{t('batch.article')}</TableHead><TableHead>{t('batch.direction_label')}</TableHead>
                            <TableHead>{t('batch.quantity')}</TableHead><TableHead>{t('batch.unit_of_measure')}</TableHead><TableHead>{t('batch.phase')}</TableHead><TableHead>{t('batch.tolerance')}</TableHead><TableHead />
                        </TableRow></TableHeader>
                        <TableBody>
                            {value.map((m, i) => (
                                <TableRow key={i} className="hover:bg-transparent">
                                    <TableCell className="sm:w-full"><Input className="sm:min-w-44" value={m.name} aria-label={t('batch.editor.name')} onChange={(e) => set(i, { name: e.target.value })} /></TableCell>
                                    <TableCell><Input value={m.key} className="font-mono sm:w-28" aria-label={t('batch.editor.key')} onChange={(e) => set(i, { key: e.target.value })} /></TableCell>
                                    <TableCell><Input className="sm:w-32" value={m.article} aria-label={t('batch.article')} onChange={(e) => set(i, { article: e.target.value })} /></TableCell>
                                    <TableCell>
                                        <NativeSelect className="sm:w-32" value={m.direction} aria-label={t('batch.direction_label')} onChange={(e) => set(i, { direction: e.target.value as Material['direction'] })}>
                                            <option value="input">{t('batch.direction.input')}</option><option value="output">{t('batch.direction.output')}</option>
                                        </NativeSelect>
                                    </TableCell>
                                    <TableCell><NumInput className="sm:w-24" value={m.quantity} aria-label={t('batch.quantity')} onChange={(v) => set(i, { quantity: v ?? 0 })} /></TableCell>
                                    <TableCell><Input className="sm:w-16" value={m.uom} aria-label={t('batch.unit_of_measure')} onChange={(e) => set(i, { uom: e.target.value })} /></TableCell>
                                    <TableCell>
                                        <NativeSelect className="sm:w-40" value={m.phase ?? ''} aria-label={t('batch.phase')} onChange={(e) => set(i, { phase: e.target.value || undefined })}>
                                            <option value="">–</option>{phases.map((x) => <option key={x.key} value={x.key}>{x.name || x.key}</option>)}
                                        </NativeSelect>
                                    </TableCell>
                                    <TableCell><NumInput className="sm:w-20" value={m.tolerance_pct} aria-label={t('batch.tolerance')} onChange={(v) => set(i, { tolerance_pct: v ?? 0 })} /></TableCell>
                                    <DeleteCell onClick={() => onChange(value.filter((_, j) => j !== i))} />
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}
            <AddButton label={t('batch.editor.add_material')} onClick={() => onChange([...value, { key: keyOf('materiale', value.map((m) => m.key)), name: '', article: '', direction: 'input', quantity: 0, uom: 'kg' }])} />
        </div>
    );
}
