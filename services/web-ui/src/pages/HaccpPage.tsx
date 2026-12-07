import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, CheckCircle2, ClipboardPen, Pencil, Plus, Smartphone, Thermometer, Trash2, Wrench } from 'lucide-react';

import { haccpApi, CCP_KINDS, DISPOSITIONS, type CCP, type CCPKind, type Deviation, type PointStatus } from '@/api/compliance';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtTime } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';
import { limitsText } from '@/lib/haccp';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field, NativeSelect, TagSelect } from '@/components/mes/common';
import SignaturesList from '@/components/compliance/SignaturesList';

const stateTone: Record<PointStatus['state'], string> = {
    within: 'border-green-500/40',
    out: 'border-amber-500 bg-amber-500/5',
    deviation: 'border-red-500 bg-red-500/5',
    no_data: '',
};

function StatusTab({ onAction }: { onAction: (d: Deviation) => void }) {
    const { t } = useTranslation();
    const { data } = useQuery({ queryKey: ['haccp-status'], queryFn: haccpApi.status, refetchInterval: 15_000 });
    if (!data) return null;
    return (
        <div className="space-y-4">
            {data.actions_required.length > 0 && (
                <div className="rounded-lg border border-red-500 bg-red-500/5 p-3">
                    <div className="mb-2 flex items-center gap-2 font-semibold text-red-600"><AlertTriangle size={16} /> {t('haccp.actions_required', { n: data.actions_required.length })}</div>
                    {data.actions_required.map((d) => (
                        <div key={d.id} className="flex flex-wrap items-center justify-between gap-2 py-1 text-sm">
                            <span><strong>{d.ccp_name}</strong> — {t('haccp.since', { at: fmtTime(d.started_at) })} — {t('haccp.peak')} {d.peak_value}</span>
                            <Button size="sm" className="gap-1" onClick={() => onAction(d)}><Wrench size={14} /> {t('haccp.corrective.record')}</Button>
                        </div>
                    ))}
                </div>
            )}
            {data.points.length === 0 ? <EmptyState icon={Thermometer} title={t('haccp.empty')} description={t('haccp.empty_hint')} /> : (
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                    {data.points.map((p) => (
                        <div key={p.ccp.id} className={cn('rounded-lg border p-3', stateTone[p.state])}>
                            <div className="flex items-start justify-between gap-2">
                                <div>
                                    <div className="font-medium">{p.ccp.name}</div>
                                    <div className="text-xs text-muted-foreground">{t(`haccp.kind.${p.ccp.kind}`)} · {limitsText(p.ccp)} · {p.ccp.tag_id ? p.ccp.tag_alias : t('haccp.manual')}</div>
                                </div>
                                <Badge variant="outline">{t(`haccp.state.${p.state}`)}</Badge>
                            </div>
                            <div className="mt-2 text-2xl font-semibold tabular-nums">
                                {p.last_record ? `${p.last_record.value} ${p.ccp.unit}` : '—'}
                            </div>
                            <div className="text-xs text-muted-foreground">
                                {p.last_record ? fmtTime(p.last_record.at) : t('haccp.no_record')}
                                {p.due && <span className="ml-2 text-amber-600">{t('haccp.due')}</span>}
                            </div>
                        </div>
                    ))}
                </div>
            )}
        </div>
    );
}

function DeviationsTab({ onAction }: { onAction: (d: Deviation) => void }) {
    const { t } = useTranslation();
    const [status, setStatus] = useState('');
    const { data: list = [] } = useQuery({ queryKey: ['haccp-deviations', status], queryFn: () => haccpApi.deviations(status || undefined), refetchInterval: 30_000 });
    return (
        <div className="space-y-3">
            <NativeSelect className="max-w-xs" value={status} onChange={(e) => setStatus(e.target.value)}>
                <option value="">{t('compliance.all')}</option>
                {['open', 'action_recorded', 'closed'].map((s) => <option key={s} value={s}>{t(`haccp.dev_status.${s}`)}</option>)}
            </NativeSelect>
            {list.length === 0 ? <EmptyState icon={CheckCircle2} title={t('haccp.no_deviations')} /> : list.map((d) => (
                <div key={d.id} className={cn('rounded-lg border p-3', d.status === 'open' && 'border-red-500')}>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                        <div>
                            <strong>{d.ccp_name}</strong> — {fmtTime(d.started_at)} → {d.ended_at ? fmtTime(d.ended_at) : t('haccp.ongoing')}
                            <div className="text-sm text-muted-foreground">{t('haccp.peak')} {d.peak_value} · {t('haccp.limits')} {limitsText(d)}{d.alarm_event_id && <> · <Link className="underline" to={`/alarms/${d.alarm_event_id}`}>{t('haccp.alarm')} #{d.alarm_event_id}</Link></>}</div>
                        </div>
                        <div className="flex items-center gap-2">
                            <Badge variant="outline">{t(`haccp.dev_status.${d.status}`)}</Badge>
                            {d.status !== 'closed' && <Button size="sm" className="gap-1" onClick={() => onAction(d)}><Wrench size={14} /> {t('haccp.corrective.record')}</Button>}
                        </div>
                    </div>
                    {d.corrective_actions?.map((a) => (
                        <div key={a.id} className="mt-2 rounded bg-muted/50 p-2 text-sm">
                            <div>{a.action_taken}</div>
                            <div className="text-xs text-muted-foreground">{t(`haccp.disposition.${a.product_disposition}`)}{a.disposition_note && ` — ${a.disposition_note}`} · {a.performed_by_name || a.performed_by} · {fmtTime(a.performed_at)}</div>
                        </div>
                    ))}
                    {d.corrective_actions?.some((a) => a.signature_id) && <div className="mt-2"><SignaturesList recordType="haccp_deviation" recordId={String(d.id)} compact /></div>}
                </div>
            ))}
        </div>
    );
}

function CCPsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data: list = [] } = useQuery({ queryKey: ['haccp-ccps'], queryFn: haccpApi.ccps });
    const [edit, setEdit] = useState<Partial<CCP> | null>(null);
    const refresh = () => { qc.invalidateQueries({ queryKey: ['haccp-ccps'] }); qc.invalidateQueries({ queryKey: ['haccp-status'] }); };
    const save = useMutation({ mutationFn: () => haccpApi.saveCCP(edit!), onSuccess: () => { refresh(); setEdit(null); }, onError: (e) => showApiError(e, t('compliance.save_failed')) });
    const del = useMutation({ mutationFn: (id: number) => haccpApi.deleteCCP(id), onSuccess: refresh });
    const numOrNull = (v: string) => (v === '' ? null : Number(v));
    return (
        <div className="space-y-3">
            {isAdmin() && <Button className="gap-2" onClick={() => setEdit({ kind: 'cold_room', unit: '°C', limit_max: 4, interval_minutes: 15, deviation_delay_s: 300, enabled: true })}><Plus size={16} /> {t('haccp.new')}</Button>}
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('compliance.name')}</TableHead><TableHead>{t('haccp.kind_label')}</TableHead><TableHead>{t('haccp.tag')}</TableHead>
                    <TableHead>{t('haccp.limits')}</TableHead><TableHead>{t('haccp.every')}</TableHead><TableHead />
                </TableRow></TableHeader>
                <TableBody>
                    {list.map((c) => (
                        <TableRow key={c.id}>
                            <TableCell>{c.name}{!c.enabled && <Badge variant="outline" className="ml-2">off</Badge>}<div className="text-xs text-muted-foreground">{c.location}</div></TableCell>
                            <TableCell>{t(`haccp.kind.${c.kind}`)}</TableCell>
                            <TableCell>{c.tag_id ? c.tag_alias : t('haccp.manual')}</TableCell>
                            <TableCell>{limitsText(c)}</TableCell>
                            <TableCell>{c.interval_minutes} min</TableCell>
                            <TableCell className="whitespace-nowrap text-right">{isAdmin() && (
                                <>
                                    <Button size="icon" variant="ghost" onClick={() => setEdit(c)}><Pencil size={14} /></Button>
                                    <Button size="icon" variant="ghost" onClick={async () => {
                                        if (await confirmAction({ title: t('haccp.delete_confirm', { name: c.name }), destructive: true })) del.mutate(c.id);
                                    }}><Trash2 size={14} /></Button>
                                </>
                            )}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            <Dialog open={edit !== null} onOpenChange={(o) => { if (!o) setEdit(null); }}>
                <DialogContent className="sm:max-w-2xl">
                    <DialogHeader><DialogTitle>{t('haccp.ccp')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="grid gap-3 md:grid-cols-2">
                            <Field label={t('compliance.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('haccp.kind_label')}>
                                <NativeSelect value={edit.kind} onChange={(e) => setEdit({ ...edit, kind: e.target.value as CCPKind })}>
                                    {CCP_KINDS.map((k) => <option key={k} value={k}>{t(`haccp.kind.${k}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('haccp.tag')}><TagSelect value={edit.tag_id ?? ''} onChange={(v) => setEdit({ ...edit, tag_id: v === '' ? null : v })} /></Field>
                            <Field label={t('haccp.location')}><Input value={edit.location ?? ''} onChange={(e) => setEdit({ ...edit, location: e.target.value })} /></Field>
                            <Field label={t('haccp.limit_min')}><Input type="number" step="any" value={edit.limit_min ?? ''} onChange={(e) => setEdit({ ...edit, limit_min: numOrNull(e.target.value) })} /></Field>
                            <Field label={t('haccp.limit_max')}><Input type="number" step="any" value={edit.limit_max ?? ''} onChange={(e) => setEdit({ ...edit, limit_max: numOrNull(e.target.value) })} /></Field>
                            <Field label={t('haccp.unit')}><Input value={edit.unit ?? ''} onChange={(e) => setEdit({ ...edit, unit: e.target.value })} /></Field>
                            <Field label={t('haccp.interval')}><Input type="number" min={1} value={edit.interval_minutes ?? 60} onChange={(e) => setEdit({ ...edit, interval_minutes: Number(e.target.value) })} /></Field>
                            <Field label={t('haccp.delay')}><Input type="number" min={0} value={edit.deviation_delay_s ?? 0} onChange={(e) => setEdit({ ...edit, deviation_delay_s: Number(e.target.value) })} /></Field>
                            <Field label={t('haccp.hazard')}><Input value={edit.hazard ?? ''} onChange={(e) => setEdit({ ...edit, hazard: e.target.value })} /></Field>
                            <div className="md:col-span-2"><Field label={t('haccp.plan')}><Textarea rows={2} value={edit.corrective_plan ?? ''} onChange={(e) => setEdit({ ...edit, corrective_plan: e.target.value })} /></Field></div>
                            <label className="flex items-center gap-2 text-sm"><Switch checked={!!edit.enabled} onCheckedChange={(v) => setEdit({ ...edit, enabled: v })} /> {t('compliance.enabled')}</label>
                        </div>
                    )}
                    <DialogFooter><Button onClick={() => save.mutate()}>{t('common.save')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function RecordsTab() {
    const { t } = useTranslation();
    const { data: list = [] } = useQuery({ queryKey: ['haccp-records'], queryFn: () => haccpApi.records(), refetchInterval: 30_000 });
    const { data: gaps = [] } = useQuery({ queryKey: ['haccp-gaps'], queryFn: haccpApi.gaps });
    const { data: vers = [] } = useQuery({ queryKey: ['haccp-verifications'], queryFn: haccpApi.verifications });
    return (
        <div className="space-y-4">
            {gaps.length > 0 && <div className="rounded border border-amber-500 p-2 text-sm text-amber-700">{t('haccp.gaps', { n: gaps.length })}</div>}
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('compliance.when')}</TableHead><TableHead>CCP</TableHead><TableHead>{t('haccp.value')}</TableHead>
                    <TableHead>{t('haccp.result')}</TableHead><TableHead>{t('haccp.source')}</TableHead><TableHead>{t('haccp.by')}</TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {list.map((r) => (
                        <TableRow key={r.id}>
                            <TableCell>{fmtTime(r.at)}</TableCell><TableCell>{r.ccp_name}</TableCell><TableCell className="tabular-nums">{r.value}</TableCell>
                            <TableCell>{r.within ? <Badge className="border-none bg-green-500/15 text-green-600">{t('haccp.within')}</Badge> : <Badge className="border-none bg-red-500/15 text-red-600">{t('haccp.out')}</Badge>}</TableCell>
                            <TableCell>{t(`haccp.src.${r.source}`)}</TableCell><TableCell>{r.recorded_by}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            {vers.length > 0 && (
                <div>
                    <div className="mb-1 font-medium">{t('haccp.verifications')}</div>
                    {vers.map((v) => <div key={v.id} className="text-sm">{fmtTime(v.verified_at)} — {v.ccp_name} — {v.kind} — {v.result} — {v.verified_by} {v.note && `— ${v.note}`}</div>)}
                </div>
            )}
        </div>
    );
}

function CorrectiveDialog({ deviation, onClose }: { deviation: Deviation | null; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [what, setWhat] = useState('');
    const [disp, setDisp] = useState<string>('held');
    const [note, setNote] = useState('');
    const save = useMutation({
        mutationFn: () => haccpApi.correctiveAction(deviation!.id, { action_taken: what, product_disposition: disp, disposition_note: note }),
        onSuccess: () => {
            ['haccp-status', 'haccp-deviations', 'esign-signatures'].forEach((k) => qc.invalidateQueries({ queryKey: [k] }));
            showApiSuccess(t('haccp.corrective.saved'));
            setWhat(''); setNote('');
            onClose();
        },
        onError: (e) => showApiError(e, t('haccp.corrective.failed')),
    });
    return (
        <Dialog open={deviation !== null} onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent>
                <DialogHeader><DialogTitle>{t('haccp.corrective.title', { name: deviation?.ccp_name })}</DialogTitle></DialogHeader>
                <div className="grid gap-3">
                    <p className="text-sm text-muted-foreground">{t('haccp.corrective.help')}</p>
                    <Field label={t('haccp.corrective.what')}><Textarea rows={3} value={what} onChange={(e) => setWhat(e.target.value)} /></Field>
                    <Field label={t('haccp.corrective.disposition')}>
                        <NativeSelect value={disp} onChange={(e) => setDisp(e.target.value)}>
                            {DISPOSITIONS.map((d) => <option key={d} value={d}>{t(`haccp.disposition.${d}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('haccp.corrective.note')}><Input value={note} onChange={(e) => setNote(e.target.value)} /></Field>
                </div>
                <DialogFooter><Button className="gap-2" disabled={!what.trim()} onClick={() => save.mutate()}><ClipboardPen size={16} /> {t('haccp.corrective.save')}</Button></DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** HACCP: the control points now, deviations and corrective actions, setup, records. */
const HaccpPage = () => {
    const { t } = useTranslation();
    const [acting, setActing] = useState<Deviation | null>(null);
    return (
        <div className="space-y-6">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div>
                    <h2 className="flex items-center gap-2 text-2xl font-semibold tracking-tight"><Thermometer size={22} /> {t('haccp.title')}</h2>
                    <p className="text-muted-foreground">{t('haccp.subtitle')}</p>
                </div>
                <Button asChild variant="outline" className="gap-2"><Link to="/haccp/reading"><Smartphone size={16} /> {t('haccp.reading.open')}</Link></Button>
            </div>
            <Tabs defaultValue="status">
                <TabsList className="flex-wrap">
                    <TabsTrigger value="status">{t('haccp.tab.status')}</TabsTrigger>
                    <TabsTrigger value="deviations">{t('haccp.tab.deviations')}</TabsTrigger>
                    <TabsTrigger value="records">{t('haccp.tab.records')}</TabsTrigger>
                    <TabsTrigger value="ccps">{t('haccp.tab.ccps')}</TabsTrigger>
                </TabsList>
                <TabsContent value="status"><StatusTab onAction={setActing} /></TabsContent>
                <TabsContent value="deviations"><DeviationsTab onAction={setActing} /></TabsContent>
                <TabsContent value="records"><RecordsTab /></TabsContent>
                <TabsContent value="ccps"><CCPsTab /></TabsContent>
            </Tabs>
            <CorrectiveDialog deviation={acting} onClose={() => setActing(null)} />
        </div>
    );
};

export default HaccpPage;
