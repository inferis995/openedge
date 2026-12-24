import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Archive as ArchiveIcon, Download, Fingerprint, Lock, Pencil, Play, Plus, ShieldCheck, Trash2, Unlock } from '@/components/icons';

import { complianceApi, type DataClass, type LegalHold, type RetentionPolicy, type TagGroup } from '@/api/compliance';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { confirmAction } from '@/lib/confirm';
import { fmtTime } from '@/lib/mesFormat';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';

const ids = (s: string) => s.split(/[,\s]+/).filter(Boolean).map(Number).filter((n) => Number.isInteger(n) && n > 0);
const CLASSES: DataClass[] = ['history', 'audit', 'reports'];

function PoliciesTab({ groups }: { groups: TagGroup[] }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data } = useQuery({ queryKey: ['ret-policies'], queryFn: complianceApi.policies });
    const [edit, setEdit] = useState<Partial<RetentionPolicy> | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['ret-policies'] });
    const save = useMutation({ mutationFn: () => complianceApi.savePolicy(edit!), onSuccess: () => { refresh(); setEdit(null); }, onError: (e) => showApiError(e, t('compliance.save_failed')) });
    const run = useMutation({
        mutationFn: (id: number) => complianceApi.runPolicy(id),
        onSuccess: (r: { archived: number; deleted: number }) => {
            refresh();
            qc.invalidateQueries({ queryKey: ['ret-archives'] });
            showApiSuccess(t('compliance.retention.ran', { archived: r.archived, deleted: r.deleted }));
        },
        onError: (e) => showApiError(e, t('compliance.retention.run_failed')),
    });
    const del = useMutation({ mutationFn: (id: number) => complianceApi.deletePolicy(id), onSuccess: refresh });
    return (
        <div className="space-y-3">
            <div className="flex items-center justify-between gap-2">
                <p className="text-sm text-muted-foreground">
                    {t('compliance.retention.help')}{data?.historian_retention_days && data.historian_retention_days !== '0' && (
                        <span className="text-status-warning"> {t('compliance.retention.global_warning', { days: data.historian_retention_days })}</span>
                    )}
                </p>
                <Button className="gap-2" onClick={() => setEdit({ data_class: 'history', retain_days: 1825, enabled: true })}><Plus size={16} /> {t('compliance.retention.new')}</Button>
            </div>
            {!data?.policies.length ? <EmptyState icon={ArchiveIcon} title={t('compliance.retention.empty')} /> : (
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('compliance.name')}</TableHead><TableHead>{t('compliance.retention.class')}</TableHead><TableHead>{t('compliance.retention.days')}</TableHead>
                        <TableHead>{t('compliance.retention.last_run')}</TableHead><TableHead />
                    </TableRow></TableHeader>
                    <TableBody>
                        {data.policies.map((p) => (
                            <TableRow key={p.id}>
                                <TableCell>{p.name}{!p.enabled && <Badge variant="outline" className="ml-2">off</Badge>}</TableCell>
                                <TableCell>{t(`compliance.class.${p.data_class}`)}{p.tag_group_id ? ` — ${groups.find((g) => g.id === p.tag_group_id)?.name ?? p.tag_group_id}` : ''}</TableCell>
                                <TableCell>{p.retain_days}</TableCell>
                                <TableCell className="text-sm">{fmtTime(p.last_run_at)}{p.last_result?.deleted !== undefined && ` — ${p.last_result.deleted} ${t('compliance.retention.deleted')}`}</TableCell>
                                <TableCell className="whitespace-nowrap text-right">
                                    <Button size="icon" variant="ghost" title={t('compliance.retention.run')} onClick={async () => {
                                        if (await confirmAction({ title: t('compliance.retention.run_confirm', { name: p.name }), destructive: true })) run.mutate(p.id);
                                    }}><Play size={16} /></Button>
                                    <Button size="icon" variant="ghost" title={t('common.edit')} onClick={() => setEdit(p)}><Pencil size={16} /></Button>
                                    <Button size="icon" variant="ghost" title={t('common.delete')} onClick={async () => {
                                        if (await confirmAction({ title: t('compliance.retention.delete_confirm', { name: p.name }), destructive: true })) del.mutate(p.id);
                                    }}><Trash2 size={16} /></Button>
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            )}
            <Dialog open={edit !== null} onOpenChange={(o) => { if (!o) setEdit(null); }}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{t('compliance.retention.policy')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="grid gap-3">
                            <Field label={t('compliance.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('compliance.retention.class')}>
                                <NativeSelect className="w-full" value={edit.data_class} onChange={(e) => setEdit({ ...edit, data_class: e.target.value as DataClass })}>
                                    {CLASSES.map((c) => <option key={c} value={c}>{t(`compliance.class.${c}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            {edit.data_class === 'history' && (
                                <Field label={t('compliance.retention.group')}>
                                    <NativeSelect className="w-full" value={edit.tag_group_id ?? ''} onChange={(e) => setEdit({ ...edit, tag_group_id: e.target.value ? Number(e.target.value) : null })}>
                                        <option value="">{t('compliance.retention.all_tags')}</option>
                                        {groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
                                    </NativeSelect>
                                </Field>
                            )}
                            <Field label={t('compliance.retention.days')}><Input type="number" min={1} value={edit.retain_days ?? 0} onChange={(e) => setEdit({ ...edit, retain_days: Number(e.target.value) })} /></Field>
                            <label className="flex items-center gap-2 text-sm"><Switch checked={!!edit.enabled} onCheckedChange={(v) => setEdit({ ...edit, enabled: v })} /> {t('compliance.enabled')}</label>
                        </div>
                    )}
                    <DialogFooter><Button onClick={() => save.mutate()}>{t('common.save')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function HoldsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: list = [] } = useQuery({ queryKey: ['ret-holds'], queryFn: () => complianceApi.holds(true) });
    const [edit, setEdit] = useState<(Partial<LegalHold> & { tags?: string }) | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['ret-holds'] });
    const create = useMutation({
        mutationFn: () => complianceApi.createHold({ ...edit!, tag_ids: ids(edit?.tags ?? ''),
            from: edit?.from ? new Date(edit.from).toISOString() : null, to: edit?.to ? new Date(edit.to).toISOString() : null }),
        onSuccess: () => { refresh(); setEdit(null); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const release = useMutation({ mutationFn: (id: number) => complianceApi.releaseHold(id), onSuccess: refresh });
    return (
        <div className="space-y-3">
            <div className="flex items-center justify-between">
                <p className="text-sm text-muted-foreground">{t('compliance.holds.help')}</p>
                <Button className="gap-2" onClick={() => setEdit({ data_class: 'history' })}><Lock size={16} /> {t('compliance.holds.new')}</Button>
            </div>
            {list.length === 0 ? <EmptyState icon={Lock} title={t('compliance.holds.empty')} /> : (
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('compliance.name')}</TableHead><TableHead>{t('compliance.retention.class')}</TableHead><TableHead>{t('compliance.holds.span')}</TableHead>
                        <TableHead>{t('compliance.holds.by')}</TableHead><TableHead />
                    </TableRow></TableHeader>
                    <TableBody>
                        {list.map((h) => (
                            <TableRow key={h.id} className={h.released_at ? 'opacity-60' : ''}>
                                <TableCell>{h.name}<div className="text-xs text-muted-foreground">{h.reason}</div></TableCell>
                                <TableCell>{t(`compliance.class.${h.data_class}`)}{h.tag_ids.length > 0 && ` — tag ${h.tag_ids.join(', ')}`}</TableCell>
                                <TableCell className="text-sm">{fmtTime(h.from ?? undefined)} → {fmtTime(h.to ?? undefined)}</TableCell>
                                <TableCell className="text-sm">{h.created_by}{h.released_at && <div>{t('compliance.holds.released', { by: h.released_by, at: fmtTime(h.released_at) })}</div>}</TableCell>
                                <TableCell className="text-right">{!h.released_at && (
                                    <Button size="icon" variant="ghost" title={t('compliance.holds.release')} onClick={async () => {
                                        if (await confirmAction({ title: t('compliance.holds.release_confirm', { name: h.name }) })) release.mutate(h.id);
                                    }}><Unlock size={16} /></Button>
                                )}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            )}
            <Dialog open={edit !== null} onOpenChange={(o) => { if (!o) setEdit(null); }}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{t('compliance.holds.new')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="grid gap-3">
                            <Field label={t('compliance.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('compliance.retention.class')}>
                                <NativeSelect className="w-full" value={edit.data_class} onChange={(e) => setEdit({ ...edit, data_class: e.target.value as LegalHold['data_class'] })}>
                                    {[...CLASSES, 'all'].map((c) => <option key={c} value={c}>{t(`compliance.class.${c}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            {edit.data_class === 'history' && <Field label={t('compliance.holds.tags')}><Input value={edit.tags ?? ''} placeholder="12, 13" onChange={(e) => setEdit({ ...edit, tags: e.target.value })} /></Field>}
                            <div className="grid grid-cols-2 gap-2">
                                <Field label={t('compliance.from')}><Input type="datetime-local" value={edit.from ?? ''} onChange={(e) => setEdit({ ...edit, from: e.target.value })} /></Field>
                                <Field label={t('compliance.to')}><Input type="datetime-local" value={edit.to ?? ''} onChange={(e) => setEdit({ ...edit, to: e.target.value })} /></Field>
                            </div>
                            <Field label={t('compliance.holds.reason')}><Input value={edit.reason ?? ''} onChange={(e) => setEdit({ ...edit, reason: e.target.value })} /></Field>
                        </div>
                    )}
                    <DialogFooter><Button onClick={() => create.mutate()}>{t('common.save')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function GroupsTab({ groups }: { groups: TagGroup[] }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [edit, setEdit] = useState<(Partial<TagGroup> & { tags?: string }) | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['ret-groups'] });
    const save = useMutation({
        mutationFn: () => complianceApi.saveTagGroup({ id: edit?.id, name: edit?.name, tag_ids: ids(edit?.tags ?? '') }),
        onSuccess: () => { refresh(); setEdit(null); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const del = useMutation({ mutationFn: (id: number) => complianceApi.deleteTagGroup(id), onSuccess: refresh, onError: (e) => showApiError(e, t('compliance.save_failed')) });
    return (
        <div className="space-y-3">
            <div className="flex items-center justify-between">
                <p className="text-sm text-muted-foreground">{t('compliance.groups.help')}</p>
                <Button className="gap-2" onClick={() => setEdit({})}><Plus size={16} /> {t('compliance.groups.new')}</Button>
            </div>
            {groups.map((g) => (
                <div key={g.id} className="flex items-center justify-between rounded border p-2">
                    <div><div className="font-medium">{g.name}</div><div className="text-xs text-muted-foreground">tag {g.tag_ids.join(', ')}</div></div>
                    <div>
                        <Button size="icon" variant="ghost" onClick={() => setEdit({ ...g, tags: g.tag_ids.join(', ') })}><Pencil size={16} /></Button>
                        <Button size="icon" variant="ghost" onClick={() => del.mutate(g.id)}><Trash2 size={16} /></Button>
                    </div>
                </div>
            ))}
            <Dialog open={edit !== null} onOpenChange={(o) => { if (!o) setEdit(null); }}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{t('compliance.groups.title')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="grid gap-3">
                            <Field label={t('compliance.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('compliance.holds.tags')}><Input value={edit.tags ?? ''} placeholder="12, 13" onChange={(e) => setEdit({ ...edit, tags: e.target.value })} /></Field>
                        </div>
                    )}
                    <DialogFooter><Button onClick={() => save.mutate()}>{t('common.save')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

function ArchivesTab() {
    const { t } = useTranslation();
    const { data: list = [] } = useQuery({ queryKey: ['ret-archives'], queryFn: complianceApi.archives });
    const download = async (id: number, cls: string) => {
        try {
            saveBlob(await complianceApi.downloadArchive(id), `archive-${id}-${cls}.zip`);
        } catch (e) {
            showApiError(e, t('compliance.audit.export_failed'));
        }
    };
    const verify = async (id: number) => {
        try {
            const c = await complianceApi.verifyArchive(id);
            if (c.ok) showApiSuccess(t('compliance.archives.ok', { rows: c.rows, files: c.files }));
            else showApiError(new Error((c.problems ?? []).join('; ')), t('compliance.archives.bad'));
        } catch (e) {
            showApiError(e, t('compliance.archives.bad'));
        }
    };
    if (list.length === 0) return <EmptyState icon={ArchiveIcon} title={t('compliance.archives.empty')} />;
    return (
        <Table>
            <TableHeader><TableRow>
                <TableHead>#</TableHead><TableHead>{t('compliance.when')}</TableHead><TableHead>{t('compliance.retention.class')}</TableHead>
                <TableHead>{t('compliance.archives.rows')}</TableHead><TableHead>sha256</TableHead><TableHead />
            </TableRow></TableHeader>
            <TableBody>
                {list.map((a) => (
                    <TableRow key={a.id}>
                        <TableCell>{a.id}</TableCell>
                        <TableCell>{fmtTime(a.created_at)}</TableCell>
                        <TableCell>{t(`compliance.class.${a.data_class}`)}</TableCell>
                        <TableCell>{a.rows} / {a.deleted_rows}</TableCell>
                        <TableCell className="font-mono text-xs" title={a.sha256}>{a.sha256.slice(0, 16)}…</TableCell>
                        <TableCell className="whitespace-nowrap text-right">
                            <Button size="icon" variant="ghost" title={t('compliance.archives.verify')} onClick={() => verify(a.id)}><ShieldCheck size={16} /></Button>
                            <Button size="icon" variant="ghost" title={t('compliance.archives.download')} onClick={() => download(a.id, a.data_class)}><Download size={16} /></Button>
                        </TableCell>
                    </TableRow>
                ))}
            </TableBody>
        </Table>
    );
}

function ProofsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: list = [] } = useQuery({ queryKey: ['ret-proofs'], queryFn: complianceApi.proofs });
    const [yesterday] = useState(() => new Date(Date.now() - 86_400_000).toISOString().slice(0, 10));
    const [day, setDay] = useState(yesterday);
    const compute = useMutation({
        mutationFn: () => complianceApi.computeProofs(day),
        onSuccess: (r) => { qc.invalidateQueries({ queryKey: ['ret-proofs'] }); showApiSuccess(t('compliance.proofs.made', { n: r.length })); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const verify = async (id: number) => {
        try {
            const c = await complianceApi.verifyProof(id);
            if (c.ok) showApiSuccess(t('compliance.proofs.ok'));
            else showApiError(new Error((c.details ?? []).join('; ')), t('compliance.proofs.changed', { tags: c.changed_tags.join(', ') }));
        } catch (e) {
            showApiError(e, t('compliance.proofs.changed', { tags: '?' }));
        }
    };
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-end justify-between gap-2">
                <p className="max-w-2xl text-sm text-muted-foreground">{t('compliance.proofs.help')}</p>
                <div className="flex items-end gap-2">
                    <Input type="date" value={day} max={yesterday} onChange={(e) => setDay(e.target.value)} />
                    <Button variant="outline" className="gap-2" onClick={() => compute.mutate()}><Fingerprint size={16} /> {t('compliance.proofs.compute')}</Button>
                </div>
            </div>
            {list.length === 0 ? <EmptyState icon={Fingerprint} title={t('compliance.proofs.empty')} /> : (
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('compliance.proofs.day')}</TableHead><TableHead>{t('compliance.retention.group')}</TableHead><TableHead>tag</TableHead>
                        <TableHead>{t('compliance.archives.rows')}</TableHead><TableHead>digest</TableHead><TableHead />
                    </TableRow></TableHeader>
                    <TableBody>
                        {list.map((p) => (
                            <TableRow key={p.id}>
                                <TableCell>{p.day}</TableCell><TableCell>{p.group_key}</TableCell><TableCell>{p.tags}</TableCell><TableCell>{p.rows}</TableCell>
                                <TableCell className="font-mono text-xs" title={p.digest}>{p.digest.slice(0, 16)}…</TableCell>
                                <TableCell className="text-right"><Button size="icon" variant="ghost" title={t('compliance.proofs.verify')} onClick={() => verify(p.id)}><ShieldCheck size={16} /></Button></TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            )}
        </div>
    );
}

/** Retention policies, legal holds, tag groups, archives and the history's integrity proofs. */
const RetentionPage = () => {
    const { t } = useTranslation();
    const { data: groups = [] } = useQuery({ queryKey: ['ret-groups'], queryFn: complianceApi.tagGroups });
    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('compliance.retention.title')}
                icon={ArchiveIcon}
                description={t('compliance.retention.subtitle')}
            />
            <Tabs defaultValue="policies">
                <TabsList className="flex-wrap">
                    <TabsTrigger value="policies">{t('compliance.retention.tab')}</TabsTrigger>
                    <TabsTrigger value="holds">{t('compliance.holds.tab')}</TabsTrigger>
                    <TabsTrigger value="groups">{t('compliance.groups.tab')}</TabsTrigger>
                    <TabsTrigger value="archives">{t('compliance.archives.tab')}</TabsTrigger>
                    <TabsTrigger value="proofs">{t('compliance.proofs.tab')}</TabsTrigger>
                </TabsList>
                <TabsContent value="policies"><PoliciesTab groups={groups} /></TabsContent>
                <TabsContent value="holds"><HoldsTab /></TabsContent>
                <TabsContent value="groups"><GroupsTab groups={groups} /></TabsContent>
                <TabsContent value="archives"><ArchivesTab /></TabsContent>
                <TabsContent value="proofs"><ProofsTab /></TabsContent>
            </Tabs>
        </div>
    );
};

export default RetentionPage;
