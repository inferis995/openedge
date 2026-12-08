import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Boxes, ClipboardCheck, History, Plus, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { qualityApi, DECISIONS, type Decision, type DispositionLine, type NcAction, type NonConformity } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { canPropose, dispositionCheck, lotPreview, money, ncActions } from '@/lib/qualityNc';
import { showApiError } from '@/lib/api-error-handler';
import { fmtNum, fmtTime } from '@/lib/mesFormat';
import { useAuthStore } from '@/stores/useAuthStore';
import { Attachments, NcStatusBadge, PersonSelect, SeverityBadge } from './common';
import { useQualityRole } from './hooks';

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
    return (
        <div className="min-w-0">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className="truncate text-sm font-medium">{children || '—'}</dd>
        </div>
    );
}

/** Asking for the owner and due date (assign) or a note (reject, cancel). */
function ActDialog({ action, nc, onClose }: { action: NcAction; nc: NonConformity; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [owner, setOwner] = useState<number | ''>(nc.owner_id ?? '');
    const [due, setDue] = useState(nc.due_at ? nc.due_at.slice(0, 10) : '');
    const [note, setNote] = useState('');
    const act = useMutation({
        mutationFn: () => qualityApi.act(nc.id, action, {
            note, owner_id: owner || undefined, due_at: due ? new Date(`${due}T23:59:00`).toISOString() : undefined,
        }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['qnc'] }); qc.invalidateQueries({ queryKey: ['qnc-list'] }); onClose(); },
        onError: (e) => showApiError(e, t('qnc.action_failed')),
    });
    const needsNote = action === 'cancel' || action === 'reject';
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-md">
                <DialogHeader><DialogTitle>{t(`qnc.act.${action}`)} · {nc.number}</DialogTitle></DialogHeader>
                {action === 'assign' && (
                    <div className="grid gap-3">
                        <div className="grid gap-1"><Label htmlFor="act-owner">{t('qnc.owner')}</Label><PersonSelect id="act-owner" value={owner} onChange={setOwner} allowNone={false} /></div>
                        <div className="grid gap-1"><Label htmlFor="act-due">{t('qnc.due')}</Label><Input id="act-due" type="date" value={due} onChange={(e) => setDue(e.target.value)} /></div>
                    </div>
                )}
                <div className="grid gap-1">
                    <Label htmlFor="act-note">{needsNote ? t('qnc.why') : t('qnc.note')}</Label>
                    <Textarea id="act-note" rows={3} value={note} onChange={(e) => setNote(e.target.value)} />
                </div>
                {action === 'approve' && <p className="text-sm text-muted-foreground">{t('qnc.approve_hint')}</p>}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={act.isPending || (needsNote && !note.trim()) || (action === 'assign' && !owner)} onClick={() => act.mutate()}
                        variant={action === 'cancel' ? 'destructive' : 'default'}>{t(`qnc.act.${action}`)}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** The disposition: what is done with each quantity, the cost, and what
 * it will do to the lot. */
function DispositionEditor({ nc, onDone }: { nc: NonConformity; onDone: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [lines, setLines] = useState<DispositionLine[]>(() => nc.dispositions?.length
        ? nc.dispositions.map((l) => ({ ...l }))
        : [{ decision: 'scrap', qty: nc.qty_affected, cost: 0 }]);
    const [note, setNote] = useState('');
    const check = dispositionCheck(lines, nc.qty_affected);
    const preview = nc.lot_id ? lotPreview(nc.lot_qty ?? 0, lines) : null;
    const save = useMutation({
        mutationFn: () => qualityApi.propose(nc.id, lines.map((l) => ({ ...l, qty: Number(l.qty) || 0, cost: Number(l.cost) || 0 })), note),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['qnc'] }); qc.invalidateQueries({ queryKey: ['qnc-list'] }); toast.success(t('qnc.proposed')); onDone(); },
        onError: (e) => showApiError(e, t('qnc.propose_failed')),
    });
    const set = (i: number, patch: Partial<DispositionLine>) => setLines((ls) => ls.map((l, j) => (j === i ? { ...l, ...patch } : l)));
    return (
        <div className="space-y-3">
            {lines.map((l, i) => (
                <div key={i} className="grid grid-cols-2 gap-2 rounded-md border p-2 sm:grid-cols-[1.4fr_0.8fr_0.8fr_1.5fr_auto]">
                    <select aria-label={t('qnc.decision')} className="h-10 rounded-md border border-input bg-background px-2 text-sm" value={l.decision}
                        onChange={(e) => set(i, { decision: e.target.value as Decision })}>
                        {DECISIONS.map((d) => <option key={d} value={d}>{t(`qnc.decision_name.${d}`)}</option>)}
                    </select>
                    <Input aria-label={t('qnc.qty')} inputMode="decimal" value={String(l.qty)} onChange={(e) => set(i, { qty: Number(e.target.value.replace(',', '.')) || 0 })} />
                    <Input aria-label={t('qnc.cost')} inputMode="decimal" value={l.cost ? String(l.cost) : ''} placeholder={l.decision === 'scrap' || l.decision === 'return_to_supplier' ? money(l.qty * nc.unit_cost, 'EUR', i18n.language) : t('qnc.cost')}
                        onChange={(e) => set(i, { cost: Number(e.target.value.replace(',', '.')) || 0 })} />
                    <Input aria-label={t('qnc.note')} value={l.notes ?? ''} placeholder={t('qnc.note')} onChange={(e) => set(i, { notes: e.target.value })} />
                    <Button type="button" variant="ghost" size="icon" aria-label={t('qnc.remove_line')} disabled={lines.length === 1}
                        onClick={() => setLines((ls) => ls.filter((_, j) => j !== i))}><Trash2 className="h-4 w-4" aria-hidden /></Button>
                </div>
            ))}
            <div className="flex flex-wrap items-center justify-between gap-2">
                <Button type="button" variant="outline" size="sm" className="gap-1" onClick={() => setLines((ls) => [...ls, { decision: 'use_as_is', qty: Math.max(0, check.missing), cost: 0 }])}>
                    <Plus className="h-4 w-4" aria-hidden />{t('qnc.add_line')}
                </Button>
                <span className={`text-sm ${check.ok ? 'text-muted-foreground' : 'font-medium text-status-critical'}`} role="status">
                    {nc.qty_affected > 0 ? t('qnc.lines_total', { sum: fmtNum(check.sum, 2), qty: fmtNum(nc.qty_affected, 2) }) : t('qnc.lines_free')}
                </span>
            </div>
            {preview && (
                <p className="flex items-center gap-2 rounded-md bg-muted/50 p-2 text-sm"><Boxes className="h-4 w-4" aria-hidden />
                    {t('qnc.lot_preview', { lot: nc.lot_code, status: t(`customFields.state.${preview.status}`, { defaultValue: preview.status }) })}</p>
            )}
            <Textarea rows={2} aria-label={t('qnc.note')} placeholder={t('qnc.note')} value={note} onChange={(e) => setNote(e.target.value)} />
            <div className="flex justify-end gap-2">
                <Button variant="outline" onClick={onDone}>{t('common.cancel')}</Button>
                <Button disabled={!check.ok || save.isPending} onClick={() => save.mutate()}>{t('qnc.propose')}</Button>
            </div>
        </div>
    );
}

/** One NC in full, with what the caller may do to it. */
export default function NcDetail({ id, compact }: { id: number; compact?: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const role = useQualityRole();
    const { user } = useAuthStore();
    const { data: nc, isLoading, error, refetch } = useQuery({ queryKey: ['qnc', id], queryFn: () => qualityApi.get(id), refetchInterval: 30_000 });
    const [acting, setActing] = useState<NcAction | null>(null);
    const [disposing, setDisposing] = useState(false);
    const act = useMutation({
        mutationFn: (a: NcAction) => qualityApi.act(id, a),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['qnc'] }); qc.invalidateQueries({ queryKey: ['qnc-list'] }); },
        onError: (e) => showApiError(e, t('qnc.action_failed')),
    });
    const capa = useMutation({
        mutationFn: () => qualityApi.createCapa({ title: nc?.title ?? '', nc_ids: [id], owner_id: nc?.owner_id ?? null, problem: nc?.description }),
        onSuccess: (c) => { qc.invalidateQueries({ queryKey: ['qnc'] }); toast.success(t('qnc.capa.created', { number: c.number })); },
        onError: (e) => showApiError(e, t('qnc.capa.create_failed')),
    });
    const actions = useMemo(() => (nc ? ncActions(nc, role) : []), [nc, role]);
    if (isLoading) return <PageSkeleton variant="form" rows={6} />;
    if (error || !nc) return <ErrorState error={error} onRetry={() => void refetch()} />;
    const lang = i18n.language;
    const run = (a: NcAction) => (a === 'assign' || a === 'cancel' || a === 'reject' || a === 'approve' ? setActing(a) : act.mutate(a));
    return (
        <div className="space-y-5">
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0 space-y-1">
                    <div className="font-mono text-xs text-muted-foreground">{nc.number}</div>
                    <h3 className="text-lg font-semibold">{nc.title}</h3>
                    <div className="flex flex-wrap gap-1"><NcStatusBadge status={nc.status} /><SeverityBadge severity={nc.severity} />
                        <ToneBadge tone="neutral" dot={false}>{t(`qnc.source.${nc.source}`)}</ToneBadge>
                        {nc.overdue && <ToneBadge tone="critical">{t('qnc.overdue')}</ToneBadge>}
                        {nc.occurrences > 1 && <ToneBadge tone="warning" dot={false}>{t('qnc.occurrences', { count: nc.occurrences })}</ToneBadge>}
                    </div>
                </div>
                <div className="flex flex-wrap gap-2">
                    {canPropose(nc, role) && !disposing && (
                        <Button size={compact ? 'lg' : 'sm'} variant={nc.status === 'disposition' ? 'outline' : 'default'} onClick={() => setDisposing(true)}>
                            {nc.status === 'disposition' ? t('qnc.change_disposition') : t('qnc.dispose')}
                        </Button>
                    )}
                    {actions.map((a) => (
                        <Button key={a} size={compact ? 'lg' : 'sm'} variant={a === 'approve' || a === 'close' ? 'default' : a === 'cancel' ? 'destructive' : 'outline'}
                            disabled={act.isPending} onClick={() => run(a)}>{t(`qnc.act.${a}`)}</Button>
                    ))}
                </div>
            </div>
            <dl className="grid grid-cols-2 gap-3 rounded-lg border p-3 sm:grid-cols-4">
                <Fact label={t('qnc.machine')}>{nc.asset}</Fact>
                <Fact label={t('qnc.order')}>{nc.order_id ? <Link className="underline" to={`/production-orders/${nc.order_id}`}>{nc.order_code}</Link> : null}{nc.operation_name && ` · ${nc.operation_name}`}</Fact>
                <Fact label={t('qnc.lot')}>{nc.lot_code && <>{nc.lot_code} <span className="text-xs text-muted-foreground">({t(`customFields.state.${nc.lot_status}`, { defaultValue: nc.lot_status })})</span></>}</Fact>
                <Fact label={t('qnc.article')}>{nc.article}</Fact>
                <Fact label={t('qnc.qty_affected')}>{fmtNum(nc.qty_affected, 2)} {nc.uom}</Fact>
                <Fact label={t('qnc.owner')}>{nc.owner}</Fact>
                <Fact label={t('qnc.due')}>{nc.due_at ? new Date(nc.due_at).toLocaleDateString() : ''}</Fact>
                <Fact label={t('qnc.copq')}>{money(nc.cost.total, 'EUR', lang)}</Fact>
                {nc.characteristic && <Fact label={t('qnc.characteristic')}>{nc.characteristic}</Fact>}
                {(nc.supplier || nc.customer) && <Fact label={nc.supplier ? t('qnc.supplier') : t('qnc.customer')}>{nc.supplier || nc.customer}</Fact>}
                <Fact label={t('qnc.opened')}>{fmtTime(nc.created_at)} · {nc.created_by}</Fact>
            </dl>
            {nc.description && <p className="whitespace-pre-wrap text-sm">{nc.description}</p>}

            <section className="space-y-2" aria-labelledby="nc-defects">
                <h4 id="nc-defects" className="text-sm font-semibold">{t('qnc.defects')}</h4>
                {nc.defects.length === 0 ? <p className="text-sm text-muted-foreground">{t('qnc.no_defects')}</p> : (
                    <ul className="flex flex-wrap gap-2">{nc.defects.map((d) => (
                        <li key={d.defect_id} className="rounded-md border px-2 py-1 text-sm"><span className="font-mono text-xs">{d.code}</span> {d.name} · <b>{fmtNum(d.qty)}</b></li>
                    ))}</ul>
                )}
            </section>

            <section className="space-y-2 rounded-lg border p-3" aria-labelledby="nc-disp">
                <h4 id="nc-disp" className="flex items-center gap-2 text-sm font-semibold"><ClipboardCheck className="h-4 w-4" aria-hidden />{t('qnc.disposition')}</h4>
                {disposing ? <DispositionEditor nc={nc} onDone={() => setDisposing(false)} /> : (nc.dispositions ?? []).length === 0 ? (
                    <p className="text-sm text-muted-foreground">{t('qnc.no_disposition')}</p>
                ) : (
                    <table className="w-full text-sm">
                        <thead><tr className="text-left text-xs text-muted-foreground"><th className="py-1">{t('qnc.decision')}</th><th className="text-right">{t('qnc.qty')}</th><th className="text-right">{t('qnc.cost')}</th><th className="pl-3">{t('qnc.note')}</th></tr></thead>
                        <tbody>{(nc.dispositions ?? []).map((l) => (
                            <tr key={l.id} className="border-t"><td className="py-1">{t(`qnc.decision_name.${l.decision}`)}</td><td className="text-right tabular-nums">{fmtNum(l.qty, 2)}</td>
                                <td className="text-right tabular-nums">{money(l.cost, 'EUR', lang)}</td><td className="pl-3 text-muted-foreground">{l.notes}</td></tr>
                        ))}</tbody>
                    </table>
                )}
                {nc.approved_at && <p className="text-xs text-muted-foreground">{t('qnc.approved_by', { who: nc.approved_by, at: fmtTime(nc.approved_at) })}{nc.approval_signature_id ? ` · ${t('qnc.signed')}` : ''}</p>}
                {nc.lot_effect && (
                    <p className="flex items-start gap-2 text-sm"><Boxes className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
                        {t('qnc.lot_effect', { lot: nc.lot_effect.lot_code, before: fmtNum(nc.lot_effect.qty_before, 2), after: fmtNum(nc.lot_effect.qty_after, 2),
                            status: t(`customFields.state.${nc.lot_effect.status_after}`, { defaultValue: nc.lot_effect.status_after }) })}
                        {nc.lot_effect.held && ` ${t('qnc.lot_held')}`}</p>
                )}
            </section>

            <section className="space-y-2" aria-labelledby="nc-att">
                <h4 id="nc-att" className="text-sm font-semibold">{t('qnc.attachments')}</h4>
                <Attachments path={`/nc/${nc.id}`} list={nc.attachments ?? []} queryKey={['qnc', id]} canRemove={(a) => role.manager || a.uploaded_by === user?.username} />
            </section>

            <section className="space-y-2" aria-labelledby="nc-capa">
                <div className="flex items-center justify-between gap-2">
                    <h4 id="nc-capa" className="text-sm font-semibold">CAPA</h4>
                    {role.manager && (nc.capas ?? []).length === 0 && nc.status !== 'cancelled' && (
                        <Button size="sm" variant="outline" disabled={capa.isPending} onClick={() => capa.mutate()}>{t('qnc.capa.open_from_nc')}</Button>
                    )}
                </div>
                {(nc.capas ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('qnc.capa.none_for_nc')}</p> : (
                    <ul className="space-y-1">{(nc.capas ?? []).map((c) => (
                        <li key={c.id}><Link className="text-sm underline" to={`/quality/capa?capa=${c.id}`}>{c.number} · {c.title}</Link> <span className="text-xs text-muted-foreground">({t(`qnc.capa.status.${c.status}`)})</span></li>
                    ))}</ul>
                )}
            </section>

            <CustomFieldsCard key={`${nc.id}-${nc.status}`} entity="nonconformity" id={nc.id} compact title={t('qnc.custom_fields')} />

            <section className="space-y-2" aria-labelledby="nc-hist">
                <h4 id="nc-hist" className="flex items-center gap-2 text-sm font-semibold"><History className="h-4 w-4" aria-hidden />{t('qnc.history')}</h4>
                <ol className="space-y-1 border-l pl-3">
                    {(nc.events ?? []).map((e, i) => (
                        <li key={i} className="text-sm">
                            <span className="text-xs text-muted-foreground">{fmtTime(e.at)} · {e.by}</span>{' '}
                            <b>{t(`qnc.event.${e.action}`, { defaultValue: e.action })}</b>
                            {e.to && e.from !== e.to && <span className="text-muted-foreground"> → {t(`qnc.status.${e.to}`, { defaultValue: e.to })}</span>}
                            {e.note && <span className="block text-muted-foreground">{e.note}</span>}
                        </li>
                    ))}
                </ol>
            </section>
            {nc.overdue && (
                <p className="flex items-center gap-2 text-sm text-status-critical"><AlertTriangle className="h-4 w-4" aria-hidden />{t('qnc.overdue_hint')}</p>
            )}
            {acting && <ActDialog action={acting} nc={nc} onClose={() => setActing(null)} />}
        </div>
    );
}
