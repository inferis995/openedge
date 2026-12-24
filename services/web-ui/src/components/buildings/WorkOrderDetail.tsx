import { useEffect, useRef, useState } from 'react';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Camera, CheckCircle2, Circle } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { cmmsApi, type WOAction, type WorkOrder } from '@/api/buildings';
import { PriorityBadge, StatusBadge } from '@/components/buildings/common';
import { apiError, money, num, openSteps } from '@/lib/buildings';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { NativeSelect } from '@/components/ui/native-select';

// One work order in full, as the office and the technician's phone show it:
// the actions its state allows, the checklist, spare parts, hours, photos
// (taken with the phone's camera), the history. `compact` is the phone's
// layout: big buttons, one column.

function Photo({ wo, id }: { wo: number; id: number }) {
    const [url, setUrl] = useState<string | null>(null);
    useEffect(() => {
        let u: string | null = null;
        cmmsApi.photoBlob(wo, id).then(b => { u = URL.createObjectURL(b); setUrl(u); }).catch(() => undefined);
        return () => { if (u) URL.revokeObjectURL(u); };
    }, [wo, id]);
    return url ? <img src={url} alt="" className="h-24 w-24 object-cover rounded border" /> : <div className="h-24 w-24 rounded border bg-muted" />;
}

export default function WorkOrderDetail({ id, compact = false }: { id: number; compact?: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const wo = useQuery({ queryKey: ['cmms-wo', id], queryFn: () => cmmsApi.workOrder(id) });
    const online = useOnlineStatus();
    const parts = useQuery({ queryKey: ['cmms-parts'], queryFn: cmmsApi.parts, enabled: !compact });
    const [notes, setNotes] = useState('');
    const [hours, setHours] = useState('');
    const [assignee, setAssignee] = useState('');
    const [part, setPart] = useState('');
    const [qty, setQty] = useState('1');
    const camera = useRef<HTMLInputElement>(null);
    const done = (w: WorkOrder) => {
        qc.setQueryData(['cmms-wo', id], w);
        qc.invalidateQueries({ queryKey: ['cmms-wos'] });
    };
    const act = useMutation({ mutationFn: (a: WOAction) => cmmsApi.act(id, a, { notes, assignee }), onSuccess: w => { done(w); setNotes(''); }, onError: e => toast.error(apiError(e)) });
    const check = useMutation({ mutationFn: (x: { item: number; done: boolean }) => cmmsApi.check(id, x.item, x.done), onSuccess: done, onError: e => toast.error(apiError(e)) });
    const labor = useMutation({ mutationFn: () => cmmsApi.addLabor(id, Number(hours)), onSuccess: w => { done(w); setHours(''); }, onError: e => toast.error(apiError(e)) });
    const use = useMutation({ mutationFn: () => cmmsApi.usePart(id, Number(part), Number(qty)), onSuccess: done, onError: e => toast.error(apiError(e)) });
    const photo = useMutation({
        mutationFn: (f: File) => cmmsApi.addPhoto(id, f),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['cmms-wo', id] }),
        onError: e => toast.error(apiError(e)),
    });
    const w = wo.data;
    if (wo.isLoading) return <PageSkeleton variant="form" rows={4} />;
    if (!w) return <ErrorState error={wo.error} onRetry={() => void wo.refetch()} />;
    const lang = i18n.language;
    const big = compact ? 'min-h-12 text-base' : '';
    const stepsLeft = openSteps(w.checklist);
    return (
        <div className="space-y-4 text-sm">
            <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-xs">{w.number}</span>
                <PriorityBadge priority={w.priority} /><StatusBadge status={w.status} />
                <span className="text-muted-foreground">{w.asset}</span>
                {w.assignee && <span className="text-muted-foreground">· {w.assignee}</span>}
            </div>
            <div className={compact ? 'text-lg font-semibold' : 'text-base font-medium'}>{w.title}</div>
            {w.description && <p className="whitespace-pre-wrap text-muted-foreground">{w.description}</p>}
            <CustomFieldsCard key={`${w.id}-${w.status}`} entity="work_order" id={w.id} compact={compact}
                onSaved={() => qc.invalidateQueries({ queryKey: ['cmms-wos'] })} />

            {(w.checklist ?? []).length > 0 && (
                <div className="space-y-1">
                    <Label>{t('bld.cmms.checklist')} · {t('vx.mwo.steps_done', { done: (w.checklist ?? []).filter(c => c.done).length, total: (w.checklist ?? []).length })}</Label>
                    {w.status !== 'in_progress' && w.allowed.includes('start') && <p className="text-xs text-muted-foreground">{t('vx.mwo.start_first')}</p>}
                    {(w.checklist ?? []).map(c => (
                        <button key={c.id} type="button" role="checkbox" aria-checked={c.done}
                            className={`flex w-full items-center gap-3 rounded-md border text-left disabled:opacity-70 ${compact ? 'min-h-12 p-3' : 'p-2'} ${c.done ? 'border-status-good/40 bg-status-good/5' : ''}`}
                            disabled={w.status !== 'in_progress' || !online} onClick={() => check.mutate({ item: c.id, done: !c.done })}>
                            {c.done ? <CheckCircle2 className="size-5 text-status-good" /> : <Circle className="size-5" />}
                            <span className={c.done ? 'line-through text-muted-foreground' : ''}>{c.text}</span>
                        </button>
                    ))}
                </div>
            )}

            {w.status === 'in_progress' && (
                <div className={`grid gap-2 ${compact ? 'grid-cols-1' : 'grid-cols-2'}`}>
                    <div className="flex items-end gap-2">
                        <div className="flex-1"><Label htmlFor={`wo-hours-${w.id}`}>{t('bld.cmms.hours')}</Label><Input id={`wo-hours-${w.id}`} type="number" inputMode="decimal" step="0.25" value={hours} onChange={e => setHours(e.target.value)} className={big} /></div>
                        <Button className={big} variant="outline" onClick={() => labor.mutate()} disabled={!Number(hours) || !online}>{t('bld.cmms.add_hours')}</Button>
                    </div>
                    {!compact && (
                        <div className="flex items-end gap-2">
                            <div className="flex-1">
                                <Label>{t('bld.cmms.part')}</Label>
                                <NativeSelect className="w-full" value={part} onChange={e => setPart(e.target.value)}>
                                    <option value="">—</option>
                                    {(parts.data ?? []).map(p => <option key={p.id} value={p.id}>{p.code} · {p.name} ({num(p.stock, lang)} {p.unit})</option>)}
                                </NativeSelect>
                            </div>
                            <Input className="w-20" type="number" value={qty} onChange={e => setQty(e.target.value)} />
                            <Button variant="outline" onClick={() => use.mutate()} disabled={!part}>{t('bld.cmms.use_part')}</Button>
                        </div>
                    )}
                    <div>
                        <input ref={camera} type="file" accept="image/*" capture="environment" className="hidden"
                            onChange={e => e.target.files?.[0] && photo.mutate(e.target.files[0])} />
                        <Button className={`w-full ${big}`} variant="outline" onClick={() => camera.current?.click()} disabled={photo.isPending || !online}>
                            <Camera className="size-4 mr-1" />{t('bld.cmms.photo')}
                        </Button>
                    </div>
                </div>
            )}

            {(w.photo_list ?? []).length > 0 && <div className="flex flex-wrap gap-2">{(w.photo_list ?? []).map(p => <Photo key={p.id} wo={w.id} id={p.id} />)}</div>}

            {w.allowed.length > 0 && (
                <div className="space-y-2">
                    {(w.allowed.includes('complete') || w.allowed.includes('hold')) && (
                        <div><Label>{t('bld.cmms.notes')}</Label><Textarea rows={compact ? 4 : 2} value={notes} onChange={e => setNotes(e.target.value)} /></div>
                    )}
                    {w.allowed.includes('assign') && !compact && (
                        <div><Label>{t('bld.cmms.assignee')}</Label><Input value={assignee} onChange={e => setAssignee(e.target.value)} /></div>
                    )}
                    {w.allowed.includes('complete') && stepsLeft > 0 && <p className="text-xs text-status-warning">{t('bld.cmms.steps_left', { n: stepsLeft })}</p>}
                    <div className={`flex flex-wrap gap-2 ${compact ? 'flex-col' : ''}`}>
                        {w.allowed.filter(a => !compact || ['start', 'hold', 'resume', 'complete'].includes(a)).map(a => (
                            <Button key={a} className={big} variant={a === 'complete' || a === 'start' ? 'default' : 'outline'}
                                disabled={!online || act.isPending || (a === 'assign' && !assignee) || (a === 'complete' && stepsLeft > 0)} onClick={() => act.mutate(a)}>
                                {t(`bld.cmms.action.${a}`)}
                            </Button>
                        ))}
                    </div>
                </div>
            )}

            <div className="grid grid-cols-1 gap-1 rounded-md bg-muted/40 p-2 text-xs sm:grid-cols-3">
                <div>{t('bld.cmms.labor')}: {num(w.labor_hours, lang, 2)} h · {money(w.labor_cost, lang)}</div>
                <div>{t('bld.cmms.parts')}: {money(w.parts_cost, lang)}</div>
                <div className="font-medium">{t('bld.cmms.total')}: {money(w.total_cost, lang)}</div>
            </div>
            {w.notes && <p className="text-xs whitespace-pre-wrap"><span className="font-medium">{t('bld.cmms.notes')}:</span> {w.notes}</p>}
            {!compact && (w.events ?? []).length > 0 && (
                <ul className="text-xs text-muted-foreground space-y-0.5">
                    {(w.events ?? []).map((e, i) => (
                        <li key={i}>{new Date(e.at).toLocaleString(lang)} · {e.by} · {e.action} {e.from && `${e.from} →`} {e.to} {e.note && `· ${e.note}`}</li>
                    ))}
                </ul>
            )}
        </div>
    );
}
