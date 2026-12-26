import { useState, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import type { WOAction, WorkOrder } from '@/api/buildings';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Textarea } from '@/components/ui/textarea';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { money, num, openSteps } from '@/lib/buildings';
import { confirmAction } from '@/lib/confirm';
import { useWorkOrder } from './useWorkOrder';
import { Costs, DueDate, PhotoButton, Photos, Steps, When, WorkOrderPriority, WorkOrderStatus } from './WorkOrderParts';

// One work order in full, in the office's window: on the left the work
// (steps, hours, parts, photos, notes), on the right what it is and what it
// costs, at the bottom the actions its state allows.

const Block = ({ title, children }: { title: string; children: ReactNode }) => (
    <section className="space-y-2">
        <h3 className="text-sm font-semibold">{title}</h3>
        {children}
    </section>
);

export default function WorkOrderDetail({ id }: { id: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { wo, parts, act, check, labor, usePart, photo } = useWorkOrder(id, { withParts: true });
    const online = useOnlineStatus();
    const [notes, setNotes] = useState('');
    const [assignee, setAssignee] = useState('');
    const w = wo.data;
    if (!w) {
        return (
            <>
                <DialogHeader><DialogTitle>{t('bld.cmms.work_order')}</DialogTitle></DialogHeader>
                {wo.isLoading ? <PageSkeleton variant="form" rows={4} /> : <ErrorState error={wo.error} onRetry={() => void wo.refetch()} />}
            </>
        );
    }
    const can = (a: WOAction) => w.allowed.includes(a);
    const stepsLeft = openSteps(w.checklist);
    const run = (action: WOAction) => act.mutate({ action, notes, assignee }, { onSuccess: () => { setNotes(''); setAssignee(''); } });
    const cancel = async () => {
        if (await confirmAction({
            title: t('vx.cmms.cancel_title', { number: w.number }), description: t('vx.cmms.cancel_desc'),
            confirmLabel: t('bld.cmms.action.cancel'), cancelLabel: t('vx.cmms.cancel_keep'), destructive: true,
        })) run('cancel');
    };
    const button = (a: WOAction, variant: 'default' | 'outline') => can(a) && (
        <Button key={a} variant={variant} disabled={!online || act.isPending || (a === 'complete' && stepsLeft > 0)} onClick={() => run(a)}>
            {t(`bld.cmms.action.${a}`)}
        </Button>
    );
    const working = w.status === 'in_progress';
    const hasNotes = can('complete') || can('hold');
    return (
        <>
            <DialogHeader>
                <span className="font-mono text-xs text-muted-foreground">{w.number}</span>
                <DialogTitle className="text-xl">{w.title}</DialogTitle>
                <div className="flex flex-wrap items-center gap-x-5 gap-y-1 pt-1 text-sm">
                    <WorkOrderStatus status={w.status} />
                    <WorkOrderPriority w={w} />
                    {w.due_at && <DueDate w={w} inline />}
                </div>
            </DialogHeader>

            <div className="grid gap-x-8 gap-y-6 border-t pt-5 md:grid-cols-[minmax(0,1fr)_18rem] md:grid-rows-[auto_1fr]">
                <div className="min-w-0 space-y-6 empty:hidden">
                    {w.description && <p className="max-w-[72ch] whitespace-pre-wrap text-sm">{w.description}</p>}
                    <Steps w={w} disabled={!working || !online} onCheck={(item, done) => check.mutate({ item, done })} />
                    {(working || (w.labor ?? []).length > 0) && (
                        <Hours w={w} open={working} disabled={!online || labor.isPending} onAdd={(h, ok) => labor.mutate(h, { onSuccess: ok })} />
                    )}
                    {(working || (w.parts ?? []).length > 0) && (
                        <Parts w={w} open={working} parts={parts.data ?? []} disabled={usePart.isPending} onUse={(x, ok) => usePart.mutate(x, { onSuccess: ok })} />
                    )}
                    {(working || (w.photo_list ?? []).length > 0) && (
                        <Block title={t('vx.cmms.photos')}>
                            <Photos w={w} />
                            {working && <PhotoButton onPick={(f) => photo.mutate(f)} disabled={photo.isPending || !online} />}
                        </Block>
                    )}
                    {w.notes && <Block title={t('bld.cmms.notes')}><p className="max-w-[72ch] whitespace-pre-wrap text-sm">{w.notes}</p></Block>}
                    {hasNotes && (
                        <Field label={t('vx.cmms.closing_notes')} htmlFor={`wo-notes-${w.id}`} hint={t('vx.cmms.notes_hint')}>
                            <Textarea id={`wo-notes-${w.id}`} rows={3} value={notes} onChange={(e) => setNotes(e.target.value)} />
                        </Field>
                    )}
                </div>

                <aside className="min-w-0 space-y-6 md:col-start-2 md:row-span-2 md:row-start-1 md:border-l md:pl-6">
                    <DetailList>
                        <DetailItem label={t('bld.cmms.asset')}>{w.asset}</DetailItem>
                        <DetailItem label={t('bld.cmms.assignee')}>{w.assignee}</DetailItem>
                        <DetailItem label={t('vx.cmms.due_field')}>{w.due_at && <When at={w.due_at} />}</DetailItem>
                        <DetailItem label={t('bld.cmms.source')}>{t(`bld.cmms.source_name.${w.source}`)}</DetailItem>
                        <DetailItem label={t('vx.cmms.opened')}><When at={w.created_at} /></DetailItem>
                        {w.started_at && <DetailItem label={t('vx.cmms.started')}><When at={w.started_at} /></DetailItem>}
                        {w.completed_at && <DetailItem label={t('vx.cmms.completed')}><When at={w.completed_at} /></DetailItem>}
                        {w.closed_at && <DetailItem label={t('vx.cmms.closed')}><When at={w.closed_at} /></DetailItem>}
                    </DetailList>
                    {can('assign') && (
                        <Field label={t('vx.cmms.assign_to')} htmlFor={`wo-assignee-${w.id}`} hint={t('vx.cmms.assignee_hint')}>
                            <div className="flex gap-2">
                                <Input id={`wo-assignee-${w.id}`} value={assignee} autoComplete="off" onChange={(e) => setAssignee(e.target.value)} />
                                <Button variant="outline" disabled={!online || act.isPending || !assignee} onClick={() => run('assign')}>{t('bld.cmms.action.assign')}</Button>
                            </div>
                        </Field>
                    )}
                    <Block title={t('vx.cmms.costs')}><Costs w={w} /></Block>
                    <CustomFieldsCard key={`${w.id}-${w.status}`} entity="work_order" id={w.id} compact plain
                        onSaved={() => qc.invalidateQueries({ queryKey: ['cmms-wos'] })} />
                </aside>
                <History w={w} />
            </div>

            {w.allowed.some((a) => a !== 'assign') && (
                <DialogFooter className="sm:items-center">
                    {can('cancel') && (
                        <Button variant="ghost" className="text-destructive hover:text-destructive sm:-ml-3 sm:mr-auto" disabled={!online || act.isPending} onClick={() => void cancel()}>
                            {t('bld.cmms.action.cancel')}
                        </Button>
                    )}
                    {can('complete') && stepsLeft > 0 && <p className="text-sm text-muted-foreground max-sm:order-last max-sm:text-center sm:mr-2">{t('bld.cmms.steps_left', { n: stepsLeft })}</p>}
                    {button('hold', 'outline')}
                    {button('reopen', 'outline')}
                    {button('start', 'default')}
                    {button('resume', 'default')}
                    {button('complete', 'default')}
                    {button('close', 'default')}
                </DialogFooter>
            )}
        </>
    );
}

/** Rows of what was logged; the row to add one more is the last. */
const Log = ({ children }: { children: ReactNode }) => <div className="divide-y rounded-lg border bg-card text-sm">{children}</div>;

function Hours({ w, open, disabled, onAdd }: { w: WorkOrder; open: boolean; disabled: boolean; onAdd: (hours: number, ok: () => void) => void }) {
    const { t, i18n } = useTranslation();
    const [hours, setHours] = useState('');
    return (
        <Block title={t('vx.cmms.hours_logged')}>
            <Log>
                {(w.labor ?? []).map((l) => (
                    <div key={l.id} className="flex items-baseline gap-4 px-3 py-2">
                        <span className="min-w-0 flex-1">{l.who}{l.note && <span className="block text-muted-foreground">{l.note}</span>}</span>
                        <span className="text-muted-foreground"><When at={l.at} /></span>
                        <span className="w-20 text-right font-medium">{num(l.hours, i18n.language, 2)} <span className="font-normal text-muted-foreground">h</span></span>
                    </div>
                ))}
                {open && (
                    <div className="flex items-center gap-2 px-3 py-2">
                        <Input type="number" inputMode="decimal" min="0" step="0.25" value={hours} aria-label={t('bld.cmms.hours')} placeholder={t('bld.cmms.hours')}
                            onChange={(e) => setHours(e.target.value)} className="w-24" />
                        <Button variant="outline" disabled={!Number(hours) || disabled} onClick={() => onAdd(Number(hours), () => setHours(''))}>{t('bld.cmms.add_hours')}</Button>
                    </div>
                )}
            </Log>
        </Block>
    );
}

function Parts({ w, open, parts, disabled, onUse }: {
    w: WorkOrder; open: boolean; disabled: boolean;
    parts: { id: number; code: string; name: string; unit: string; stock: number }[];
    onUse: (x: { part: number; qty: number }, ok: () => void) => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const [part, setPart] = useState('');
    const [qty, setQty] = useState('1');
    return (
        <Block title={t('vx.cmms.parts_used')}>
            <Log>
                {(w.parts ?? []).map((p) => (
                    <div key={p.id} className="flex items-baseline gap-4 px-3 py-2">
                        <span className="min-w-0 flex-1">{p.name}<span className="ml-2 font-mono text-xs text-muted-foreground">{p.code}</span></span>
                        <span className="whitespace-nowrap font-medium">{num(p.qty, lang, 2)} <span className="font-normal text-muted-foreground">{p.unit}</span></span>
                        <span className="w-20 text-right">{money(p.qty * p.unit_cost, lang)}</span>
                    </div>
                ))}
                {open && (
                    <div className="flex flex-wrap items-center gap-2 px-3 py-2">
                        <NativeSelect className="min-w-0 flex-1 max-sm:basis-full" value={part} aria-label={t('bld.cmms.part')} onChange={(e) => setPart(e.target.value)}>
                            <option value="">{t('vx.cmms.pick_part')}</option>
                            {parts.map((p) => <option key={p.id} value={p.id}>{t('vx.cmms.in_stock', { name: p.name, stock: num(p.stock, lang), unit: p.unit })}</option>)}
                        </NativeSelect>
                        <Input className="w-20 text-right" type="number" inputMode="decimal" min="0" step="any" aria-label={t('vx.cmms.qty')} value={qty} onChange={(e) => setQty(e.target.value)} />
                        <Button variant="outline" disabled={!part || !Number(qty) || disabled}
                            onClick={() => onUse({ part: Number(part), qty: Number(qty) }, () => { setPart(''); setQty('1'); })}>{t('bld.cmms.use_part')}</Button>
                    </div>
                )}
            </Log>
        </Block>
    );
}

function History({ w }: { w: WorkOrder }) {
    const { t } = useTranslation();
    const events = w.events ?? [];
    if (events.length === 0) return null;
    return (
        <section className="min-w-0 space-y-2">
            <h3 className="text-sm font-semibold">{t('vx.cmms.history')}</h3>
            <ul className="divide-y border-y text-sm">
                {events.map((e, i) => {
                    // The note of an order just opened is where it comes from.
                    const note = e.action === 'create' ? t(`bld.cmms.source_name.${e.note}`, { defaultValue: e.note }) : e.note;
                    // Opened by a plan, not by a person: "plan" is the server's word.
                    const byPlan = e.by === 'plan' && (e.note === 'schedule' || e.note === 'condition');
                    return (
                        <li key={i} className="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-4 py-2 sm:grid-cols-[7rem_6rem_minmax(0,1fr)]">
                            <span className="text-muted-foreground"><When at={e.at} /></span>
                            <span className="font-medium">{t(`vx.cmms.event.${e.action}`, { defaultValue: e.action })}</span>
                            <span className="min-w-0 max-sm:col-start-2">
                                {byPlan ? t('vx.cmms.by_plan') : e.by}
                                {note && !byPlan && <span className="block whitespace-pre-wrap text-muted-foreground">{note}</span>}
                            </span>
                        </li>
                    );
                })}
            </ul>
        </section>
    );
}
