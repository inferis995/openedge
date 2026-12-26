import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import type { WOAction } from '@/api/buildings';
import { ChevronLeft, Minus, Plus } from '@/components/icons';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Textarea } from '@/components/ui/textarea';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { duration, num, openSteps } from '@/lib/buildings';
import { useNow, useWorkOrder } from './useWorkOrder';
import { Costs, DueDate, PhotoButton, Photos, Steps, WorkOrderPriority, WorkOrderStatus } from './WorkOrderParts';
import { workedMs } from './workOrderDue';

// One work order in the technician's hand: what to do, the steps, the hours
// and the photos in one column of big targets; start, hold and complete
// always at the bottom of the screen, under the thumb.

const BIG = 'h-14 flex-1 text-base';

export default function WorkOrderPhone({ id }: { id: number }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const { wo, act, check, labor, photo } = useWorkOrder(id);
    const online = useOnlineStatus();
    const [asking, setAsking] = useState<'hold' | 'complete' | null>(null);
    const [notes, setNotes] = useState('');
    const [hours, setHours] = useState('');
    const w = wo.data;
    const working = w?.status === 'in_progress';
    const now = useNow(working);

    const back = (
        <Button asChild variant="ghost" className="-ml-3 h-11 text-muted-foreground">
            <Link to="/m/work-orders"><ChevronLeft size={18} aria-hidden />{t('bld.cmms.my_work_orders')}</Link>
        </Button>
    );
    if (!w) {
        return (
            <>
                {back}
                <PageHeader title={t('bld.cmms.work_order')} />
                {wo.isLoading ? <PageSkeleton variant="form" rows={4} /> : <ErrorState error={wo.error} onRetry={() => void wo.refetch()} />}
            </>
        );
    }

    const can = (a: WOAction) => w.allowed.includes(a);
    const stepsLeft = openSteps(w.checklist);
    const run = (action: WOAction) => act.mutate({ action, notes, assignee: '' }, { onSuccess: () => { setNotes(''); setAsking(null); } });
    const step = (d: number) => setHours(String(Math.min(24, Math.max(0, (Number(hours) || 0) + d))));
    const worked = workedMs(w.events, now) / 3600_000;
    const busy = !online || act.isPending;

    return (
        <>
            {back}
            <PageHeader title={w.title} className="mt-0!">
                <p className="text-base text-muted-foreground">{w.asset}</p>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 pt-1 text-sm">
                    <WorkOrderPriority w={w} />
                    {w.status !== 'open' && w.status !== 'assigned' && <WorkOrderStatus status={w.status} />}
                    <DueDate w={w} inline withNone />
                </div>
            </PageHeader>

            {w.description && <p className="whitespace-pre-wrap text-base">{w.description}</p>}
            {w.notes && (
                <section className="space-y-1">
                    <h3 className="text-base font-semibold">{t('bld.cmms.notes')}</h3>
                    <p className="whitespace-pre-wrap text-base">{w.notes}</p>
                </section>
            )}
            <Steps w={w} big disabled={!working || !online} onCheck={(item, done) => check.mutate({ item, done })} />

            {working && (
                <section className="space-y-3">
                    <div className="flex items-baseline justify-between gap-3">
                        <h3 className="text-base font-semibold">{t('vx.cmms.hours_logged')}</h3>
                        <span className="text-sm text-muted-foreground">{t('vx.mwo.logged_h', { h: num(w.labor_hours, lang, 2) })}</span>
                    </div>
                    <p className="text-base">{t('vx.mwo.worked_for', { time: duration(worked) })}</p>
                    <div className="flex gap-2">
                        <Button variant="outline" className="size-14 shrink-0" aria-label={t('vx.mwo.less')} disabled={!Number(hours)} onClick={() => step(-0.5)}><Minus size={20} aria-hidden /></Button>
                        <Input type="number" inputMode="decimal" min="0" max="24" step="0.25" value={hours} aria-label={t('bld.cmms.hours')} placeholder="0"
                            onChange={(e) => setHours(e.target.value)} className="h-14 min-w-0 flex-1 text-center text-xl font-semibold max-sm:h-14 max-sm:text-xl" />
                        <Button variant="outline" className="size-14 shrink-0" aria-label={t('vx.mwo.more')} onClick={() => step(0.5)}><Plus size={20} aria-hidden /></Button>
                    </div>
                    <Button variant="outline" className="h-12 w-full text-base" disabled={!Number(hours) || !online || labor.isPending}
                        onClick={() => labor.mutate(Number(hours), { onSuccess: () => setHours('') })}>{t('bld.cmms.add_hours')}</Button>
                </section>
            )}

            {(working || (w.photo_list ?? []).length > 0) && (
                <section className="space-y-3">
                    <h3 className="text-base font-semibold">{t('vx.cmms.photos')}</h3>
                    <Photos w={w} />
                    {working && <PhotoButton className="h-12 w-full text-base" onPick={(f) => photo.mutate(f)} disabled={photo.isPending || !online} />}
                </section>
            )}

            <CustomFieldsCard key={`${w.id}-${w.status}`} entity="work_order" id={w.id} compact plain
                onSaved={() => qc.invalidateQueries({ queryKey: ['cmms-wos'] })} />
            <section className="space-y-1">
                <h3 className="text-base font-semibold">{t('vx.cmms.costs')}</h3>
                <Costs w={w} />
            </section>
            <p className="font-mono text-xs text-muted-foreground">{w.number}</p>

            {/* Above the app's bottom bar on a phone, at the foot of the column on a larger screen. */}
            <div className="h-24 md:hidden" aria-hidden />
            <div className="fixed inset-x-0 bottom-[calc(3.5rem+1px+env(safe-area-inset-bottom))] z-40 border-t bg-card px-4 py-3 md:sticky md:bottom-0 md:rounded-lg md:border" data-testid="work-order-actions">
                {can('complete') && stepsLeft > 0 && <p className="pb-2 text-center text-sm text-muted-foreground">{t('bld.cmms.steps_left', { n: stepsLeft })}</p>}
                <div className="flex gap-3">
                    {can('hold') && <Button variant="outline" className={BIG} disabled={busy} onClick={() => setAsking('hold')}>{t('bld.cmms.action.hold')}</Button>}
                    {can('start') && <Button className={BIG} disabled={busy} onClick={() => run('start')}>{t('vx.mwo.start')}</Button>}
                    {can('resume') && <Button className={BIG} disabled={busy} onClick={() => run('resume')}>{t('vx.mwo.resume')}</Button>}
                    {can('complete') && <Button className={BIG} disabled={busy || stepsLeft > 0} onClick={() => setAsking('complete')}>{t('bld.cmms.action.complete')}</Button>}
                    {!(['hold', 'start', 'resume', 'complete'] as const).some(can) && (
                        <Button asChild variant="outline" className={BIG}><Link to="/m/work-orders">{t('vx.mwo.back')}</Link></Button>
                    )}
                </div>
            </div>

            {/* The note is asked when it is needed; it stays written if the window is closed. */}
            <Dialog open={asking !== null} onOpenChange={(o) => { if (!o) setAsking(null); }}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{t(asking === 'hold' ? 'vx.mwo.hold_title' : 'vx.mwo.complete_title')}</DialogTitle></DialogHeader>
                    <Field label={t(asking === 'hold' ? 'vx.mwo.hold_notes' : 'vx.mwo.complete_notes')} htmlFor="mwo-notes" optional>
                        <Textarea id="mwo-notes" rows={4} className="text-base" value={notes} onChange={(e) => setNotes(e.target.value)} />
                    </Field>
                    <DialogFooter>
                        <Button className="h-14 w-full text-base" disabled={busy || asking === null} onClick={() => asking && run(asking)}>
                            {t(asking === 'hold' ? 'vx.mwo.hold_title' : 'vx.mwo.complete_title')}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}
