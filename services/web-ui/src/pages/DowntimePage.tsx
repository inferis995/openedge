import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import { PauseCircle, Plus, Trash2, Pencil } from 'lucide-react';

import { mesApi, type DowntimeEvent, type Reason } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { flattenTree, formatDuration, paretoOption, reasonTree } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { confirmAction } from '@/lib/confirm';
import { Field, Figure, MachineSelect, NativeSelect, TagSelect } from '@/components/mes/common';
import { fmtTime } from '@/lib/mesFormat';
import { JustifyDialog } from '@/components/mes/JustifyDialog';

const DowntimePage = () => {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    return (
        <div className="space-y-6">
            <div>
                <h2 className="flex items-center gap-2 text-2xl font-semibold tracking-tight"><PauseCircle size={22} /> {t('mes.downtime.title')}</h2>
                <p className="text-muted-foreground">{t('mes.downtime.subtitle')}</p>
            </div>
            <Tabs defaultValue="events">
                <TabsList>
                    <TabsTrigger value="events">{t('mes.downtime.tab_events')}</TabsTrigger>
                    <TabsTrigger value="pareto">{t('mes.downtime.tab_pareto')}</TabsTrigger>
                    <TabsTrigger value="reasons">{t('mes.downtime.tab_reasons')}</TabsTrigger>
                    {isAdmin() && <TabsTrigger value="detectors">{t('mes.downtime.tab_detectors')}</TabsTrigger>}
                </TabsList>
                <TabsContent value="events"><EventsTab /></TabsContent>
                <TabsContent value="pareto"><ParetoTab /></TabsContent>
                <TabsContent value="reasons"><ReasonsTab /></TabsContent>
                {isAdmin() && <TabsContent value="detectors"><DetectorsTab /></TabsContent>}
            </Tabs>
        </div>
    );
};

function EventsTab() {
    const { t } = useTranslation();
    const [machine, setMachine] = useState<number | ''>('');
    const [onlyOpen, setOnlyOpen] = useState(false);
    const [justifying, setJustifying] = useState<DowntimeEvent | null>(null);
    const { data: events = [] } = useQuery({
        queryKey: ['mes-downtime', machine, onlyOpen],
        queryFn: () => mesApi.downtime({ asset_id: machine || undefined, unjustified: onlyOpen }),
        refetchInterval: 10_000,
    });
    return (
        <div className="space-y-3 pt-3">
            <div className="flex flex-wrap items-center gap-4">
                <div className="w-64"><MachineSelect value={machine} onChange={setMachine} allowAll /></div>
                <label className="flex items-center gap-2 text-sm"><Switch checked={onlyOpen} onCheckedChange={setOnlyOpen} /> {t('mes.downtime.only_unjustified')}</label>
            </div>
            <div className="overflow-x-auto rounded-md border">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('mes.machine')}</TableHead>
                            <TableHead>{t('mes.downtime.start')}</TableHead>
                            <TableHead>{t('mes.downtime.duration')}</TableHead>
                            <TableHead>{t('mes.downtime.reason')}</TableHead>
                            <TableHead>{t('mes.downtime.order')}</TableHead>
                            <TableHead>{t('mes.downtime.shift')}</TableHead>
                            <TableHead />
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {events.map((e) => (
                            <TableRow key={e.id}>
                                <TableCell>{e.asset_name}</TableCell>
                                <TableCell className="whitespace-nowrap">{fmtTime(e.start_at)}</TableCell>
                                <TableCell>{formatDuration(e.seconds)}{!e.end_at && <Badge className="ml-2 border-none bg-red-500/15 text-red-600">{t('mes.downtime.ongoing')}</Badge>}</TableCell>
                                <TableCell>{e.reason_name ? <>{e.reason_name} <span className="text-xs text-muted-foreground">({t(`mes.category.${e.category}`)})</span></> : <span className="text-amber-600">{t('mes.downtime.to_justify')}</span>}</TableCell>
                                <TableCell>{e.order_code || '—'}</TableCell>
                                <TableCell>{e.shift_name || '—'}</TableCell>
                                <TableCell><Button size="sm" variant="outline" onClick={() => setJustifying(e)}>{t('mes.downtime.justify')}</Button></TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            <JustifyDialog event={justifying} onClose={() => setJustifying(null)} />
        </div>
    );
}

function isoDaysAgo(days: number) {
    return new Date(Date.now() - days * 86_400_000).toISOString();
}

function ParetoTab() {
    const { t } = useTranslation();
    const [groupBy, setGroupBy] = useState('reason');
    const [machine, setMachine] = useState<number | ''>('');
    const [days, setDays] = useState(7);
    const from = isoDaysAgo(days);
    const { data } = useQuery({
        queryKey: ['mes-pareto', groupBy, machine, days],
        queryFn: () => mesApi.pareto({ group_by: groupBy, asset_id: machine || undefined, from }),
    });
    const { data: rel } = useQuery({
        queryKey: ['mes-reliability', machine, days],
        queryFn: () => mesApi.reliability({ asset_id: machine || undefined, from }),
    });
    const label = (b: { key: string; label: string }) =>
        b.key === 'unjustified' || b.key === 'unjustified_stop' ? t('mes.downtime.to_justify')
            : groupBy === 'category' ? t(`mes.category.${b.key}`) : b.label || t('mes.downtime.no_shift');
    return (
        <div className="space-y-4 pt-3">
            <div className="grid gap-3 sm:grid-cols-3">
                <NativeSelect value={groupBy} onChange={(e) => setGroupBy(e.target.value)} aria-label={t('mes.downtime.group_by')}>
                    {['reason', 'machine', 'shift', 'category', 'loss'].map((g) => <option key={g} value={g}>{t(`mes.downtime.by.${g}`)}</option>)}
                </NativeSelect>
                <MachineSelect value={machine} onChange={setMachine} allowAll />
                <NativeSelect value={days} onChange={(e) => setDays(Number(e.target.value))}>
                    {[1, 7, 30, 90].map((d) => <option key={d} value={d}>{t('mes.last_days', { count: d })}</option>)}
                </NativeSelect>
            </div>
            <div className="grid grid-cols-2 gap-3 md:grid-cols-5">
                <Figure label={t('mes.downtime.stops')} value={String(data?.stops ?? 0)} />
                <Figure label={t('mes.downtime.duration')} value={formatDuration(data?.seconds ?? 0)} />
                <Figure label={t('mes.downtime.to_justify')} value={String(data?.unjustified_stops ?? 0)} tone={data?.unjustified_stops ? 'warn' : undefined} />
                <Figure label="MTBF" value={rel?.failures ? formatDuration(rel.mtbf_seconds) : '—'} />
                <Figure label="MTTR" value={rel?.failures ? formatDuration(rel.mttr_seconds) : '—'} />
            </div>
            {data && data.bars.length > 0 && (
                <ReactECharts style={{ height: 360 }} option={paretoOption(data.bars, label, { minutes: t('mes.downtime.minutes'), cumulative: t('mes.downtime.cumulative') })} />
            )}
        </div>
    );
}

function ReasonsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data } = useQuery({ queryKey: ['mes-reasons'], queryFn: mesApi.reasons });
    const rows = useMemo(() => flattenTree(reasonTree(data?.reasons ?? [])), [data]);
    const [edit, setEdit] = useState<Partial<Reason> | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-reasons'] });
    const save = useMutation({
        mutationFn: () => mesApi.saveReason(edit!),
        onSuccess: () => { refresh(); setEdit(null); },
        onError: (e) => showApiError(e, t('mes.downtime.reason_failed')),
    });
    const seed = useMutation({ mutationFn: mesApi.seedReasons, onSuccess: refresh, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: (id: number) => mesApi.deleteReason(id), onSuccess: refresh, onError: (e) => showApiError(e) });
    return (
        <div className="space-y-3 pt-3">
            {isAdmin() && (
                <div className="flex gap-2">
                    <Button className="gap-2" onClick={() => setEdit({ category: 'unplanned', active: true, sort_order: 0 })}><Plus size={16} /> {t('mes.downtime.new_reason')}</Button>
                    {rows.length === 0 && <Button variant="outline" onClick={() => seed.mutate()}>{t('mes.downtime.seed')}</Button>}
                </div>
            )}
            <div className="overflow-x-auto rounded-md border">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('mes.downtime.code')}</TableHead>
                            <TableHead>{t('mes.downtime.name')}</TableHead>
                            <TableHead>{t('mes.downtime.category')}</TableHead>
                            <TableHead>{t('mes.downtime.oee_loss')}</TableHead>
                            <TableHead />
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {rows.map((r) => (
                            <TableRow key={r.id} className={r.active ? '' : 'opacity-50'}>
                                <TableCell style={{ paddingLeft: 16 + r.depth * 20 }} className="font-mono text-xs">{r.code}</TableCell>
                                <TableCell>{r.name}</TableCell>
                                <TableCell>{t(`mes.category.${r.category}`)}</TableCell>
                                <TableCell>{r.oee_loss ? t(`mes.loss.${r.oee_loss}`) : '—'}</TableCell>
                                <TableCell className="text-right">
                                    {isAdmin() && (
                                        <>
                                            <Button size="icon" variant="ghost" onClick={() => setEdit(r)} aria-label={t('common.edit')}><Pencil size={14} /></Button>
                                            <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={async () => {
                                                if (await confirmAction({ title: t('mes.downtime.delete_reason', { name: r.name }), destructive: true })) del.mutate(r.id);
                                            }}><Trash2 size={14} /></Button>
                                        </>
                                    )}
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            <Dialog open={!!edit} onOpenChange={(o) => !o && setEdit(null)}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{edit?.id ? t('mes.downtime.edit_reason') : t('mes.downtime.new_reason')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="grid gap-3 sm:grid-cols-2">
                            <Field label={t('mes.downtime.code')}><Input value={edit.code ?? ''} onChange={(e) => setEdit({ ...edit, code: e.target.value })} /></Field>
                            <Field label={t('mes.downtime.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('mes.downtime.parent')}>
                                <NativeSelect value={edit.parent_id ?? ''} onChange={(e) => setEdit({ ...edit, parent_id: e.target.value ? Number(e.target.value) : undefined })}>
                                    <option value="">—</option>
                                    {rows.filter((r) => r.id !== edit.id).map((r) => <option key={r.id} value={r.id}>{'  '.repeat(r.depth)}{r.code} {r.name}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.downtime.category')}>
                                <NativeSelect value={edit.category} onChange={(e) => setEdit({ ...edit, category: e.target.value as Reason['category'] })}>
                                    <option value="unplanned">{t('mes.category.unplanned')}</option>
                                    <option value="planned">{t('mes.category.planned')}</option>
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.downtime.oee_loss')}>
                                <NativeSelect value={edit.oee_loss ?? ''} onChange={(e) => setEdit({ ...edit, oee_loss: e.target.value })}>
                                    <option value="">—</option>
                                    {(data?.oee_losses ?? []).map((l) => <option key={l} value={l}>{t(`mes.loss.${l}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.downtime.sort')}><Input type="number" value={edit.sort_order ?? 0} onChange={(e) => setEdit({ ...edit, sort_order: Number(e.target.value) })} /></Field>
                            <label className="flex items-center gap-2 text-sm"><Switch checked={edit.active !== false} onCheckedChange={(v) => setEdit({ ...edit, active: v })} /> {t('mes.active')}</label>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button disabled={save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function DetectorsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: list = [] } = useQuery({ queryKey: ['mes-detectors'], queryFn: mesApi.detectors });
    const [asset, setAsset] = useState<number | ''>('');
    const [source, setSource] = useState<'state' | 'run_tag'>('state');
    const [runTag, setRunTag] = useState<number | ''>('');
    const [minSeconds, setMinSeconds] = useState(60);
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-detectors'] });
    const save = useMutation({
        mutationFn: () => mesApi.saveDetector({ asset_id: Number(asset), source, run_tag_id: runTag || undefined, min_seconds: minSeconds, enabled: true }),
        onSuccess: () => { refresh(); showApiSuccess(t('mes.downtime.detector_saved')); },
        onError: (e) => showApiError(e, t('mes.downtime.detector_failed')),
    });
    const del = useMutation({ mutationFn: (id: number) => mesApi.deleteDetector(id), onSuccess: refresh });
    return (
        <div className="space-y-4 pt-3">
            <p className="text-sm text-muted-foreground">{t('mes.downtime.detectors_hint')}</p>
            <div className="grid items-end gap-3 sm:grid-cols-5">
                <Field label={t('mes.machine')}><MachineSelect value={asset} onChange={setAsset} /></Field>
                <Field label={t('mes.downtime.source')}>
                    <NativeSelect value={source} onChange={(e) => setSource(e.target.value as 'state' | 'run_tag')}>
                        <option value="state">{t('mes.downtime.source_state')}</option>
                        <option value="run_tag">{t('mes.downtime.source_run_tag')}</option>
                    </NativeSelect>
                </Field>
                {source === 'run_tag' ? <Field label={t('mes.downtime.run_tag')}><TagSelect value={runTag} onChange={setRunTag} /></Field> : <div />}
                <Field label={t('mes.downtime.min_seconds')}><Input type="number" min={0} value={minSeconds} onChange={(e) => setMinSeconds(Number(e.target.value))} /></Field>
                <Button disabled={!asset || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
            </div>
            <div className="rounded-md border">
                <Table>
                    <TableBody>
                        {list.map((d) => (
                            <TableRow key={d.id}>
                                <TableCell>{d.asset_name}</TableCell>
                                <TableCell>{d.source === 'state' ? t('mes.downtime.source_state') : `${t('mes.downtime.source_run_tag')} #${d.run_tag_id}`}</TableCell>
                                <TableCell>{t('mes.downtime.min_seconds')}: {d.min_seconds}</TableCell>
                                <TableCell className="text-right"><Button size="icon" variant="ghost" onClick={() => del.mutate(d.id)} aria-label={t('common.delete')}><Trash2 size={14} /></Button></TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
        </div>
    );
}

export default DowntimePage;
