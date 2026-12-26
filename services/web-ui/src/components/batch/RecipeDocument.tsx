// A version that nobody can change any more (or not yet): the recipe as a
// document, read from top to bottom, with its formula and its materials.
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

import type { EquipmentClass, FormulaParam, Material, Phase, Procedure, Write } from '@/api/batch';
import { stagesOf } from '@/lib/batch';
import { fmtNum } from '@/lib/mesFormat';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { conditionText, lasting, lowerFirst, rangeText, recipeFormula, sheetEnd, shown, writeText, type Formula } from './text';

/** The box of a table: on a phone the rows are cards and the box goes. */
const BOX = 'overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent';
const Quiet = ({ children }: { children: ReactNode }) => <p className="rounded-lg border bg-card px-4 py-6 text-center text-sm text-muted-foreground">{children}</p>;

export function ProcedureDocument({ value, classes }: { value: Procedure; classes: EquipmentClass[] }) {
    const { t } = useTranslation();
    const formula = recipeFormula(value);
    const phases = value.unit_procedures.flatMap((u) => u.operations.flatMap((o) => o.phases));
    const number = new Map(phases.map((p, i) => [p.key, i + 1]));
    if (value.unit_procedures.length === 0) return <Quiet>{t('batch.recipes.no_procedure')}</Quiet>;
    return (
        <div className="space-y-4">
            {value.unit_procedures.map((up, i) => (
                <section key={up.key} className="overflow-hidden rounded-lg border bg-card">
                    <div className="flex flex-wrap items-baseline justify-between gap-x-4 px-4 py-3">
                        <h3 className="text-base font-semibold">{up.name}</h3>
                        <p className="text-sm text-muted-foreground">
                            {[classes.find((c) => c.id === up.equipment_class_id)?.name, up.parallel && i > 0 && lowerFirst(t('batch.with_phase', { phase: value.unit_procedures[i - 1].name }))].filter(Boolean).join(', ')}
                        </p>
                    </div>
                    {up.operations.map((op, k) => (
                        <div key={op.key}>
                            <h4 className="border-y bg-muted/70 px-4 py-1.5 text-xs font-semibold text-muted-foreground">
                                {op.name}{op.parallel && k > 0 && <span className="font-normal">, {lowerFirst(t('batch.with_phase', { phase: up.operations[k - 1].name }))}</span>}
                            </h4>
                            <ol className="divide-y">
                                {stagesOf(op.phases).flatMap((stage) => stage.map((p, m) => (
                                    <PhaseSheet key={p.key} p={p} n={number.get(p.key) ?? 0} formula={formula} beside={m > 0 ? stage[0].name : undefined}
                                        after={(p.after ?? []).map((x) => phases.find((y) => y.key === x)?.name ?? x)} />
                                )))}
                            </ol>
                        </div>
                    ))}
                </section>
            ))}
        </div>
    );
}

function PhaseSheet({ p, n, formula, beside, after }: { p: Phase; n: number; formula: Formula; beside?: string; after: string[] }) {
    const { t } = useTranslation();
    const writes = (w?: Write[]) => (w?.length ? <Lines items={w.map((x) => writeText(x, formula))} /> : null);
    const facts: [string, ReactNode][] = [
        [t('batch.sheet.after'), after.join(', ')],
        [t('batch.sheet.starts'), p.condition && conditionText(p.condition, formula)],
        [t('batch.sheet.writes'), writes(p.parameters)],
        [t('batch.sheet.ends'), sheetEnd(t, p, formula)],
        [t('batch.sheet.records'), p.record?.length ? <Lines items={p.record.map((r) => [r.name || r.key, lowerFirst(rangeText(t, r.min, r.max, r.unit)) || r.unit].filter(Boolean).join(', '))} /> : null],
        [t('batch.sheet.timeout'), p.timeout_s ? lasting(p.timeout_s) : null],
        [t('batch.editor.on_hold'), writes(p.on_hold)],
        [t('batch.editor.on_restart'), writes(p.on_restart)],
        [t('batch.editor.on_stop'), writes(p.on_stop)],
        [t('batch.editor.on_abort'), writes(p.on_abort)],
    ];
    return (
        <li className="grid grid-cols-[1.5rem_minmax(0,1fr)] gap-x-3 gap-y-2 px-4 py-3 text-sm lg:grid-cols-[1.5rem_minmax(0,2fr)_minmax(0,3fr)]">
            <span className="text-right text-muted-foreground">{n}</span>
            <div className="min-w-0 space-y-1">
                <p className="font-medium">{p.name}</p>
                {beside && <p className="text-xs text-muted-foreground">{t('batch.with_phase', { phase: beside })}</p>}
                {p.instructions && <p className="whitespace-pre-line text-muted-foreground">{p.instructions}</p>}
            </div>
            <dl className="min-w-0 space-y-1 max-lg:col-start-2">
                {facts.filter(([, v]) => v).map(([k, v]) => (
                    <div key={k} className="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 max-sm:grid-cols-[6rem_minmax(0,1fr)]">
                        <dt className="text-muted-foreground">{k}</dt><dd className="min-w-0 break-words">{v}</dd>
                    </div>
                ))}
            </dl>
        </li>
    );
}

const Lines = ({ items }: { items: string[] }) => <ul>{items.map((x, i) => <li key={i}>{x}</li>)}</ul>;

export function FormulaSheet({ value }: { value: FormulaParam[] }) {
    const { t } = useTranslation();
    if (value.length === 0) return <Quiet>{t('batch.no_formula')}</Quiet>;
    return (
        <div className={BOX}>
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('batch.parameter')}</TableHead><TableHead>{t('batch.editor.key')}</TableHead>
                    <TableHead className="text-right">{t('batch.default')}</TableHead><TableHead className="pl-8">{t('batch.limits_head')}</TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {value.map((f) => (
                        <TableRow key={f.key}>
                            <TableCell className="font-medium">{f.name || f.key}</TableCell>
                            <TableCell className="font-mono">{f.key}</TableCell>
                            <TableCell className="whitespace-nowrap text-right"><span><span className="font-medium">{shown(f.default)}</span>{f.unit && <span className="text-muted-foreground"> {f.unit}</span>}</span></TableCell>
                            <TableCell className="sm:pl-8">{f.fixed ? t('batch.fixed') : rangeText(t, f.min, f.max, f.unit) || '–'}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}

export function MaterialsSheet({ value, phaseName }: { value: Material[]; phaseName: (key: string) => string }) {
    const { t } = useTranslation();
    if (value.length === 0) return <Quiet>{t('batch.no_materials')}</Quiet>;
    return (
        <div className={BOX}>
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('batch.material')}</TableHead><TableHead>{t('batch.article')}</TableHead><TableHead>{t('batch.direction_label')}</TableHead>
                    <TableHead>{t('batch.phase')}</TableHead><TableHead className="text-right">{t('batch.quantity')}</TableHead><TableHead className="text-right">{t('batch.tolerance')}</TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {value.map((m) => (
                        <TableRow key={m.key}>
                            <TableCell className="font-medium">{m.name || m.key}</TableCell>
                            <TableCell>{m.article || '–'}</TableCell>
                            <TableCell>{t(`batch.direction.${m.direction}`)}</TableCell>
                            <TableCell>{m.phase ? phaseName(m.phase) : '–'}</TableCell>
                            <TableCell className="whitespace-nowrap text-right"><span><span className="font-medium">{fmtNum(m.quantity, 3)}</span><span className="text-muted-foreground"> {m.uom}</span></span></TableCell>
                            <TableCell className="whitespace-nowrap text-right">{m.tolerance_pct ? <span>±{fmtNum(m.tolerance_pct, 2)}<span className="text-muted-foreground"> %</span></span> : '–'}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}
