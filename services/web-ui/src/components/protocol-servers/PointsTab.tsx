import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Share2 } from '@/components/icons';
import {
    BACNET_TYPES, COMMANDABLE, duplicates, pointProblem, protocolServersApi, type BACnetType, type ExposedPoint,
} from '@/api/protocolServers';
import { Field, FieldGroup, MachineSelect } from '@/components/mes/common';
import { SaveBar } from '@/components/settings/SettingsForm';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';

const PAGE = 100;

export function PointsTab({ readOnly }: { readOnly: boolean }) {
    const q = useQuery({ queryKey: ['protocol-servers', 'points'], queryFn: protocolServersApi.points });
    return (
        <QueryState isLoading={q.isLoading} error={q.data ? undefined : q.error} onRetry={() => void q.refetch()}>
            {q.data && <PointsEditor stored={q.data} readOnly={readOnly} refetch={() => void q.refetch()} />}
        </QueryState>
    );
}

function PointsEditor({ stored, readOnly, refetch }: { stored: ExposedPoint[]; readOnly: boolean; refetch: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [draft, setDraft] = useState<ExposedPoint[] | null>(null);
    const [machine, setMachine] = useState<number | ''>('');
    const [filter, setFilter] = useState('');
    const [onlyBad, setOnlyBad] = useState(false);
    const [limit, setLimit] = useState(PAGE);
    const [editing, setEditing] = useState<ExposedPoint | null>(null);
    const [saving, setSaving] = useState(false);
    const rows = draft ?? stored;
    const storedIds = useMemo(() => new Set(stored.map((r) => r.tag_id)), [stored]);
    const dup = useMemo(() => duplicates(rows), [rows]);
    const isBad = (r: ExposedPoint) => pointProblem(r) !== null || dup.has(r.tag_id);
    const badCount = rows.filter(isBad).length;
    const found = rows.filter((r) => (!onlyBad || !badCount || isBad(r))
        && (!filter || `${r.alias} ${r.bacnet_name} ${r.opcua_path}`.toLowerCase().includes(filter.toLowerCase())));
    const change = (tagId: number, patch: Partial<ExposedPoint>) =>
        setDraft(rows.map((r) => (r.tag_id === tagId ? { ...r, ...patch } : r)));

    const generate = async () => {
        try {
            const pts = await protocolServersApi.generate(machine === '' ? {} : { asset_ids: [machine] });
            const have = new Set(rows.map((r) => r.tag_id));
            const added = pts.filter((p) => !have.has(p.tag_id));
            if (!added.length) {
                showApiSuccess(t('protocolServers.points.nothing_new'));
                return;
            }
            setDraft([...rows, ...added]);
            showApiSuccess(t('protocolServers.points.generated', { count: added.length }));
        } catch (e) {
            showApiError(e);
        }
    };
    const save = async () => {
        const bad = rows.find(isBad);
        if (bad) {
            showApiError(new Error(t('protocolServers.points.fix_first', { alias: bad.alias ?? bad.tag_id })));
            return;
        }
        setSaving(true);
        try {
            const res = await protocolServersApi.savePoints(rows);
            await qc.invalidateQueries({ queryKey: ['protocol-servers'] });
            setDraft(null);
            showApiSuccess(t('protocolServers.points.saved', { count: res.saved }));
        } catch (e) {
            showApiError(e);
        } finally {
            setSaving(false);
        }
    };
    const remove = async (r: ExposedPoint) => {
        if (storedIds.has(r.tag_id)) {
            const name = r.alias ?? String(r.tag_id);
            if (!(await confirmAction({ title: t('protocolServers.points.remove_confirm', { name }), description: t('protocolServers.points.remove_desc'),
                confirmLabel: t('protocolServers.points.remove'), destructive: true }))) return;
            try {
                await protocolServersApi.deletePoints([r.tag_id]);
                await qc.invalidateQueries({ queryKey: ['protocol-servers', 'points'] });
            } catch (e) {
                showApiError(e);
                return;
            }
        }
        // The other changes not saved yet stay.
        setDraft((d) => d && d.filter((x) => x.tag_id !== r.tag_id));
    };

    return (
        <Section title={t('protocolServers.tab.points')} description={t('protocolServers.points.hint')}>
            <div className="flex flex-wrap items-end justify-between gap-3">
                {rows.length > 0 && <SearchInput className="w-full sm:w-72" placeholder={t('protocolServers.points.filter')} value={filter} onValueChange={(v) => { setFilter(v); setLimit(PAGE); }} />}
                {!readOnly && (
                    <div className="flex flex-wrap items-end gap-2">
                        <div className="w-64 max-w-full space-y-1.5">
                            <Label htmlFor="ps-machine">{t('protocolServers.points.from_machine')}</Label>
                            <MachineSelect id="ps-machine" value={machine} onChange={setMachine} allowAll />
                        </div>
                        <Button variant="outline" onClick={() => void generate()}>{t('protocolServers.points.generate')}</Button>
                    </div>
                )}
            </div>
            {badCount > 0 && (
                <div className="flex flex-wrap items-center gap-3 text-sm">
                    <p className="text-status-critical">{t('protocolServers.points.to_fix', { count: badCount })}</p>
                    <Button variant="outline" size="sm" aria-pressed={onlyBad} onClick={() => setOnlyBad(!onlyBad)}>{onlyBad ? t('protocolServers.points.show_all') : t('protocolServers.points.show_bad')}</Button>
                </div>
            )}
            <div className="overflow-hidden rounded-lg border bg-card">
                {rows.length === 0 ? (
                    <EmptyState icon={Share2} title={t('protocolServers.points.empty')} description={readOnly ? undefined : t('protocolServers.points.empty_desc')} />
                ) : found.length === 0 ? (
                    <p className="p-6 text-center text-sm text-muted-foreground">{t('protocolServers.points.no_match')}</p>
                ) : (
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('protocolServers.points.tag')}</TableHead>
                                <TableHead>BACnet</TableHead>
                                <TableHead>OPC UA</TableHead>
                                <TableHead>{t('protocolServers.points.writable')}</TableHead>
                                {!readOnly && <TableHead className="w-0"><span className="sr-only">{t('common.actions')}</span></TableHead>}
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {found.slice(0, limit).map((r) => {
                                const problem = pointProblem(r);
                                const name = r.alias ?? String(r.tag_id);
                                return (
                                    <TableRow key={r.tag_id}>
                                        <TableCell className="align-top">
                                            <div className="min-w-0">
                                                <p className="break-words font-medium">{name}</p>
                                                <p className="text-xs text-muted-foreground">{r.data_type}{r.units && `, ${r.units}`}{!storedIds.has(r.tag_id) && `, ${t('protocolServers.points.new')}`}</p>
                                                {problem && <p className="text-xs text-status-critical">{t(`protocolServers.problem.${problem}`)}</p>}
                                                {dup.has(r.tag_id) && <p className="text-xs text-status-critical">{t('protocolServers.problem.duplicate')}</p>}
                                            </div>
                                        </TableCell>
                                        <TableCell className="align-top">
                                            <Exposed on={r.bacnet_enabled} label={`BACnet, ${name}`} readOnly={readOnly} onChange={(v) => change(r.tag_id, { bacnet_enabled: v })}
                                                lines={[`${r.bacnet_type} ${r.bacnet_instance}`, r.bacnet_name]} />
                                        </TableCell>
                                        <TableCell className="align-top">
                                            <Exposed on={r.opcua_enabled} label={`OPC UA, ${name}`} readOnly={readOnly} onChange={(v) => change(r.tag_id, { opcua_enabled: v })} lines={[r.opcua_path]} />
                                        </TableCell>
                                        <TableCell className="align-top">
                                            <Switch checked={r.writable} aria-label={`${t('protocolServers.points.writable')}, ${name}`}
                                                disabled={readOnly || !COMMANDABLE.includes(r.bacnet_type)} onCheckedChange={(v) => change(r.tag_id, { writable: v })} />
                                        </TableCell>
                                        {!readOnly && (
                                            <TableCell className="align-top">
                                                <RowActions label={name} actions={[
                                                    { id: 'edit', label: t('common.edit'), onSelect: () => setEditing(r) },
                                                    { id: 'remove', label: t('protocolServers.points.remove'), destructive: true, separatorBefore: true, onSelect: () => void remove(r) },
                                                ]} />
                                            </TableCell>
                                        )}
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                )}
                {found.length > limit && (
                    <div className="flex flex-wrap items-center justify-between gap-3 border-t px-4 py-3 text-sm text-muted-foreground">
                        {t('protocolServers.points.shown', { shown: limit, total: found.length })}
                        <Button variant="outline" size="sm" onClick={() => setLimit(limit + PAGE)}>{t('protocolServers.points.show_more')}</Button>
                    </div>
                )}
            </div>
            {draft && !readOnly && (
                <div className="rounded-lg border bg-card px-5 py-3 md:sticky md:bottom-0">
                    <SaveBar dirty saving={saving} onSave={() => void save()} onReset={() => { setDraft(null); refetch(); }} className="w-full" />
                </div>
            )}
            {editing && (
                <PointDialog point={editing} onClose={() => setEditing(null)} onDone={(p) => { change(p.tag_id, p); setEditing(null); }} />
            )}
        </Section>
    );
}

function Exposed({ on, label, lines, readOnly, onChange }: { on: boolean; label: string; lines: string[]; readOnly: boolean; onChange: (v: boolean) => void }) {
    return (
        <div className="flex min-w-0 items-start gap-3 max-sm:flex-row-reverse">
            <Switch checked={on} disabled={readOnly} onCheckedChange={onChange} aria-label={label} />
            <div className={on ? 'min-w-0' : 'min-w-0 text-muted-foreground'}>
                {lines.map((l, i) => <p key={i} className={i === lines.length - 1 && i > 0 ? 'break-all font-mono text-xs text-muted-foreground' : 'break-all font-mono text-xs'}>{l || '–'}</p>)}
            </div>
        </div>
    );
}

/** One point's address on the two servers. Applied to the list; saved with it. */
function PointDialog({ point, onClose, onDone }: { point: ExposedPoint; onClose: () => void; onDone: (p: ExposedPoint) => void }) {
    const { t } = useTranslation();
    const [p, setP] = useState(point);
    const set = (patch: Partial<ExposedPoint>) => setP({ ...p, ...patch });
    const problem = pointProblem(p);
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{point.alias ?? point.tag_id}</DialogTitle>
                    <DialogDescription>{t('protocolServers.points.edit_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); onDone(p); }}>
                    <FieldGroup title="BACnet">
                        <Field label={t('protocolServers.points.object_type')}>
                            <NativeSelect className="w-full" value={p.bacnet_type} onChange={(e) => set({ bacnet_type: e.target.value as BACnetType })}>
                                {BACNET_TYPES.map((bt) => <option key={bt} value={bt}>{t(`protocolServers.type.${bt}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('protocolServers.points.instance')}>
                            <Input type="number" value={p.bacnet_instance} onChange={(e) => set({ bacnet_instance: Number(e.target.value) })} />
                        </Field>
                        <Field label={t('protocolServers.points.object_name')} className="sm:col-span-2">
                            <Input className="font-mono" value={p.bacnet_name} onChange={(e) => set({ bacnet_name: e.target.value })} />
                        </Field>
                        <Field label={t('protocolServers.points.units')}>
                            <Input value={p.units} onChange={(e) => set({ units: e.target.value })} />
                        </Field>
                        <Field label={t('protocolServers.points.cov')} hint={t('protocolServers.points.cov_hint')}>
                            <Input type="number" step="any" min={0} value={p.cov_increment} onChange={(e) => set({ cov_increment: Number(e.target.value) })} />
                        </Field>
                    </FieldGroup>
                    <FieldGroup title="OPC UA">
                        <Field label={t('protocolServers.points.opcua_path')} className="sm:col-span-2">
                            <Input className="font-mono" value={p.opcua_path} onChange={(e) => set({ opcua_path: e.target.value })} />
                        </Field>
                    </FieldGroup>
                    {problem && <p role="alert" className="text-sm text-status-critical">{t(`protocolServers.problem.${problem}`)}</p>}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit">{t('protocolServers.points.apply')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
