import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ClipboardList, Plus } from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { cmmsApi, type WOPriority } from '@/api/buildings';
import { PriorityBadge, StatusBadge, Tile } from '@/components/buildings/common';
import WorkOrderDetail from '@/components/buildings/WorkOrderDetail';
import { apiError, lastDays, money, num, PRIORITY_ORDER } from '@/lib/buildings';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The work orders: active first by priority, the backlog and the month's
// figures; a new one by hand; one in full in a dialog.

function NewWorkOrder({ onClose }: { onClose: (id?: number) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const assets = useQuery({ queryKey: ['cmms-assets'], queryFn: cmmsApi.assets });
    const [title, setTitle] = useState('');
    const [description, setDescription] = useState('');
    const [asset, setAsset] = useState('');
    const [priority, setPriority] = useState<WOPriority>('medium');
    const [assignee, setAssignee] = useState('');
    const [steps, setSteps] = useState('');
    const save = useMutation({
        mutationFn: () => cmmsApi.create({ title, description, asset_id: asset ? Number(asset) : null, priority, assignee,
            checklist: steps.split('\n').map(s => s.trim()).filter(Boolean) }),
        onSuccess: w => {
            qc.invalidateQueries({ queryKey: ['cmms-wos'] });
            onClose(w.id);
        },
        onError: e => toast.error(apiError(e)),
    });
    return (
        <Dialog open onOpenChange={o => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t('bld.cmms.new')}</DialogTitle></DialogHeader>
                <div className="grid grid-cols-2 gap-3 text-sm">
                    <div className="col-span-2"><Label>{t('bld.cmms.title_field')}</Label><Input value={title} onChange={e => setTitle(e.target.value)} /></div>
                    <div className="col-span-2"><Label>{t('bld.cmms.description')}</Label><Textarea rows={3} value={description} onChange={e => setDescription(e.target.value)} /></div>
                    <div>
                        <Label>{t('bld.cmms.asset')}</Label>
                        <select className="w-full rounded-md border bg-background p-2" value={asset} onChange={e => setAsset(e.target.value)}>
                            <option value="">—</option>
                            {(assets.data ?? []).map(a => <option key={a.id} value={a.id}>{a.code} · {a.name}</option>)}
                        </select>
                    </div>
                    <div>
                        <Label>{t('bld.cmms.priority_field')}</Label>
                        <select className="w-full rounded-md border bg-background p-2" value={priority} onChange={e => setPriority(e.target.value as WOPriority)}>
                            {PRIORITY_ORDER.map(p => <option key={p} value={p}>{t(`bld.cmms.priority.${p}`)}</option>)}
                        </select>
                    </div>
                    <div className="col-span-2"><Label>{t('bld.cmms.assignee')}</Label><Input value={assignee} onChange={e => setAssignee(e.target.value)} /></div>
                    <div className="col-span-2"><Label>{t('bld.cmms.checklist_lines')}</Label><Textarea rows={3} value={steps} onChange={e => setSteps(e.target.value)} /></div>
                </div>
                <DialogFooter><Button onClick={() => save.mutate()} disabled={!title || save.isPending}>{t('bld.save')}</Button></DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

export default function CmmsPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [params, setParams] = useSearchParams();
    const [creating, setCreating] = useState(false);
    const [onlyActive, setOnlyActive] = useState(true);
    const open = Number(params.get('wo')) || null;
    const wos = useQuery({
        queryKey: ['cmms-wos', selectedOrgId, onlyActive],
        queryFn: () => cmmsApi.workOrders(onlyActive ? { status: 'open,assigned,in_progress,on_hold' } : {}),
        enabled: !!selectedOrgId,
        refetchInterval: 30_000,
    });
    const month = lastDays(30);
    const kpis = useQuery({ queryKey: ['cmms-kpis', selectedOrgId], queryFn: () => cmmsApi.kpis(month.from, month.to), enabled: !!selectedOrgId });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const k = kpis.data;
    const lang = i18n.language;
    const show = (id: number | null) => setParams(id ? { wo: String(id) } : {});
    return (
        <div className="space-y-4 p-4">
            <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-2xl font-semibold flex items-center gap-2"><ClipboardList className="h-6 w-6" />{t('bld.cmms.title')}</h1>
                <span className="ml-auto flex gap-2">
                    <Button asChild size="sm" variant="outline"><Link to="/cmms/assets">{t('bld.cmms.assets')}</Link></Button>
                    <Button asChild size="sm" variant="outline"><Link to="/cmms/parts">{t('bld.cmms.parts')}</Link></Button>
                    <Button size="sm" onClick={() => setCreating(true)}><Plus className="h-4 w-4 mr-1" />{t('bld.cmms.new')}</Button>
                </span>
            </div>
            <div className="grid grid-cols-2 md:grid-cols-6 gap-3">
                <Tile label={t('bld.cmms.backlog')} value={String(k?.backlog.open ?? '—')} />
                <Tile label={t('bld.cmms.overdue')} value={String(k?.backlog.overdue ?? '—')} tone={k?.backlog.overdue ? 'bad' : undefined} />
                <Tile label={t('bld.cmms.completed_30')} value={String(k?.completed ?? '—')} />
                <Tile label={t('bld.cmms.preventive_share')} value={num(k?.preventive_share, lang, 1)} unit="%" />
                <Tile label={t('bld.cmms.cost_30')} value={money((k?.labor_cost ?? 0) + (k?.parts_cost ?? 0), lang)} />
                <Tile label={t('bld.cmms.mttr')} value={num(k?.reliability[0]?.mttr_hours, lang, 1)} unit="h" />
            </div>
            <Card>
                <CardContent className="pt-4">
                    <label className="flex items-center gap-2 text-sm mb-2">
                        <input type="checkbox" checked={onlyActive} onChange={e => setOnlyActive(e.target.checked)} />{t('bld.cmms.only_active')}
                    </label>
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('bld.cmms.number')}</TableHead>
                                <TableHead>{t('bld.cmms.title_field')}</TableHead>
                                <TableHead>{t('bld.cmms.asset')}</TableHead>
                                <TableHead>{t('bld.cmms.priority_field')}</TableHead>
                                <TableHead>{t('bld.cmms.status_field')}</TableHead>
                                <TableHead>{t('bld.cmms.assignee')}</TableHead>
                                <TableHead>{t('bld.cmms.source')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.total')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {(wos.data ?? []).map(w => (
                                <TableRow key={w.id} className="cursor-pointer" onClick={() => show(w.id)}>
                                    <TableCell className="font-mono text-xs">{w.number}</TableCell>
                                    <TableCell>{w.title}</TableCell>
                                    <TableCell>{w.asset}</TableCell>
                                    <TableCell><PriorityBadge priority={w.priority} /></TableCell>
                                    <TableCell><StatusBadge status={w.status} /></TableCell>
                                    <TableCell>{w.assignee}</TableCell>
                                    <TableCell>{t(`bld.cmms.source_name.${w.source}`)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{money(w.total_cost, lang)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
            {open && (
                <Dialog open onOpenChange={o => !o && show(null)}>
                    <DialogContent className="max-w-3xl max-h-[90vh] overflow-y-auto">
                        <DialogHeader><DialogTitle>{t('bld.cmms.work_order')}</DialogTitle></DialogHeader>
                        <WorkOrderDetail id={open} />
                    </DialogContent>
                </Dialog>
            )}
            {creating && <NewWorkOrder onClose={id => { setCreating(false); if (id) show(id); }} />}
        </div>
    );
}
