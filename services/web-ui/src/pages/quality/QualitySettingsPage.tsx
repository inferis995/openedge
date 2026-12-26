import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ClipboardX, Plus, Trash2 } from '@/components/icons';
import { toast } from 'sonner';
import { qualityApi, SEVERITIES, SIX_M, type Defect, type QualitySettings, type Severity, type SixM } from '@/api/qualityNc';
import { PersonSelect } from '@/components/quality/common';
import { useQualityRole } from '@/components/quality/hooks';
import { Group, NumberField, Panel, PeopleList, SwitchRow } from '@/components/quality/settingsParts';
import { SaveBar } from '@/components/settings/SettingsForm';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** What the server accepts (internal/qms/store.go). */
const inRange = (s: QualitySettings) => SEVERITIES.every((x) => (s.due_days[x] ?? 0) >= 0 && (s.due_days[x] ?? 0) <= 365)
    && s.escalate_after_days >= 0 && s.escalate_after_days <= 90 && s.effectiveness_days >= 0 && s.effectiveness_days <= 730
    && s.attachment_max_kb >= 64 && s.attachment_max_kb <= 20480;

function Rules({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['qnc-settings', selectedOrgId], queryFn: qualityApi.settings, enabled: !!selectedOrgId });
    // What was changed here; the server's settings until then, so a refetch never undoes the typing.
    const [draft, setDraft] = useState<QualitySettings | null>(null);
    const s = draft ?? q.data;
    const save = useMutation({
        mutationFn: (v: QualitySettings) => qualityApi.saveSettings(v),
        onSuccess: async () => { await qc.invalidateQueries({ queryKey: ['qnc-settings'] }); setDraft(null); toast.success(t('qnc.saved')); },
        onError: (e) => showApiError(e, t('qnc.settings.save_failed')),
    });
    const toggle = (id: string, key: 'auto_spc' | 'auto_sample_failed' | 'auto_lot_quarantine' | 'quarantine_on_open' | 'two_person', name: string) => s && (
        <SwitchRow id={id} label={t(`qnc.settings.${name}`)} hint={t(`qnc.settings.${name}_hint`)} checked={s[key]} disabled={!admin} onChange={(v) => setDraft({ ...s, [key]: v })} />
    );
    return (
        <Section title={t('qnc.settings.rules')} description={admin ? undefined : t('qnc.settings.read_only')}>
            <Panel footer={admin && s ? <SaveBar className="w-full" dirty={!!draft} saving={save.isPending} valid={s.currency.length === 3 && inRange(s)} onSave={() => save.mutate(s)} onReset={() => setDraft(null)} /> : undefined}>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()} skeleton="form">
                {s && (
                    <>
                        <Group title={t('qnc.settings.auto')}>
                            <div className="divide-y">
                                {toggle('q-auto-spc', 'auto_spc', 'auto_spc')}
                                {toggle('q-auto-sample', 'auto_sample_failed', 'auto_sample')}
                                {toggle('q-auto-lot', 'auto_lot_quarantine', 'auto_lot')}
                            </div>
                            <Field label={t('qnc.settings.auto_severity')} htmlFor="q-sev">
                                <NativeSelect id="q-sev" className="w-full sm:w-48" disabled={!admin} value={s.auto_severity} onChange={(e) => setDraft({ ...s, auto_severity: e.target.value as Severity })}>
                                    {SEVERITIES.map((x) => <option key={x} value={x}>{t(`qnc.severity.${x}`)}</option>)}
                                </NativeSelect>
                            </Field>
                        </Group>
                        <Group title={t('qnc.settings.decide')}>
                            <div className="divide-y">
                                {toggle('q-quarantine', 'quarantine_on_open', 'quarantine_on_open')}
                                {toggle('q-two', 'two_person', 'two_person')}
                            </div>
                        </Group>
                        <Group title={t('qnc.settings.times')} help={t('qnc.settings.times_help')}>
                            <div className="grid gap-4 sm:grid-cols-3">
                                {SEVERITIES.map((x) => (
                                    <NumberField key={x} id={`q-due-${x}`} label={t(`qnc.severity.${x}`)} unit={t('qnc.days')} min={0} max={365} disabled={!admin}
                                        value={s.due_days[x] ?? 0} onChange={(n) => setDraft({ ...s, due_days: { ...s.due_days, [x]: n || 0 } })} />
                                ))}
                                <NumberField id="q-esc" label={t('qnc.settings.escalate')} unit={t('qnc.settings.days_late')} min={0} max={90} disabled={!admin}
                                    value={s.escalate_after_days} onChange={(n) => setDraft({ ...s, escalate_after_days: n || 0 })} />
                                <NumberField id="q-eff" label={t('qnc.capa.effectiveness_days')} unit={t('qnc.capa.days_after_actions')} min={0} max={730} disabled={!admin}
                                    value={s.effectiveness_days} onChange={(n) => setDraft({ ...s, effectiveness_days: n || 0 })} />
                            </div>
                        </Group>
                        <Group title={t('qnc.settings.other')}>
                            <div className="grid gap-4 sm:grid-cols-3">
                                <Field label={t('qnc.settings.currency')} htmlFor="q-cur" hint={t('qnc.settings.currency_hint')}>
                                    <Input id="q-cur" className="w-28" maxLength={3} disabled={!admin} value={s.currency} onChange={(e) => setDraft({ ...s, currency: e.target.value.toUpperCase() })} />
                                </Field>
                                <NumberField id="q-kb" label={t('qnc.settings.attachment_kb')} unit="KB" min={64} max={20480} disabled={!admin}
                                    value={s.attachment_max_kb} onChange={(n) => setDraft({ ...s, attachment_max_kb: n || 0 })} />
                            </div>
                        </Group>
                    </>
                )}
            </QueryState>
            </Panel>
        </Section>
    );
}

function NewDefect({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
    const { t } = useTranslation();
    const [d, setD] = useState<Partial<Defect>>({ category: 'method', severity: 'major' });
    const save = useMutation({ mutationFn: () => qualityApi.saveDefect(d), onSuccess: () => { onSaved(); onClose(); }, onError: (e) => showApiError(e, t('qnc.settings.defect_failed')) });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('qnc.settings.new_defect')}</DialogTitle>
                    <DialogDescription>{t('qnc.settings.new_defect_help')}</DialogDescription>
                </DialogHeader>
                <form id="defect-form" className="grid gap-4 sm:grid-cols-[8rem_1fr]" onSubmit={(e) => { e.preventDefault(); if (d.code && d.name) save.mutate(); }}>
                    <Field label={t('qnc.settings.code')} htmlFor="d-code"><Input id="d-code" value={d.code ?? ''} onChange={(e) => setD({ ...d, code: e.target.value.toUpperCase() })} /></Field>
                    <Field label={t('qnc.settings.name')} htmlFor="d-name"><Input id="d-name" value={d.name ?? ''} onChange={(e) => setD({ ...d, name: e.target.value })} /></Field>
                    <div className="grid gap-4 sm:col-span-2 sm:grid-cols-2">
                        <Field label={t('qnc.settings.category')} htmlFor="d-cat">
                            <NativeSelect id="d-cat" className="w-full" value={d.category} onChange={(e) => setD({ ...d, category: e.target.value as SixM })}>
                                {SIX_M.map((m) => <option key={m} value={m}>{t(`qnc.six_m.${m}`)}</option>)}</NativeSelect>
                        </Field>
                        <Field label={t('qnc.severity_field')} htmlFor="d-sev">
                            <NativeSelect id="d-sev" className="w-full" value={d.severity} onChange={(e) => setD({ ...d, severity: e.target.value as Severity })}>
                                {SEVERITIES.map((m) => <option key={m} value={m}>{t(`qnc.severity.${m}`)}</option>)}</NativeSelect>
                        </Field>
                    </div>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="defect-form" disabled={!d.code || !d.name || save.isPending}>{t('qnc.settings.add_defect')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function DefectCatalog({ manager }: { manager: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const [adding, setAdding] = useState(false);
    const q = useQuery({ queryKey: ['qnc-defects-all', selectedOrgId], queryFn: () => qualityApi.defects(true), enabled: !!selectedOrgId });
    const refresh = () => { qc.invalidateQueries({ queryKey: ['qnc-defects-all'] }); qc.invalidateQueries({ queryKey: ['qnc-defects'] }); };
    const seed = useMutation({ mutationFn: qualityApi.seedDefects, onSuccess: (r) => { toast.success(t('qnc.settings.seeded', { count: r.added })); refresh(); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: qualityApi.deleteDefect, onSuccess: (r) => { if (r.deactivated) toast.info(t('qnc.settings.deactivated')); refresh(); }, onError: (e) => showApiError(e) });
    const rows = q.data ?? [];
    return (
        <Section title={t('qnc.settings.catalog')} description={t('qnc.settings.catalog_help')}
            actions={manager && <>
                <Button variant="outline" disabled={seed.isPending} onClick={() => seed.mutate()}>{t('qnc.settings.seed')}</Button>
                <Button variant="outline" onClick={() => setAdding(true)}><Plus className="size-4" aria-hidden />{t('qnc.settings.add_defect')}</Button>
            </>}>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? (
                    <div className="rounded-lg border bg-card"><EmptyState icon={ClipboardX} title={t('qnc.settings.no_defects')} description={t('qnc.settings.no_defects_hint')} /></div>
                ) : (
                    <div className="overflow-hidden rounded-lg border bg-card">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('qnc.settings.name')}</TableHead><TableHead>{t('qnc.settings.code')}</TableHead>
                                <TableHead>{t('qnc.settings.category')}</TableHead><TableHead>{t('qnc.severity_field')}</TableHead>{manager && <TableHead className="w-12"><span className="sr-only">{t('common.actions')}</span></TableHead>}
                            </TableRow></TableHeader>
                            <TableBody>
                                {rows.map((d) => (
                                    <TableRow key={d.id}>
                                        <TableCell className={d.active ? 'font-medium' : 'text-muted-foreground'}><span>{d.name}{!d.active && <Badge variant="outline" className="ml-2">{t('qnc.settings.inactive')}</Badge>}</span></TableCell>
                                        <TableCell><span className="font-mono text-xs">{d.code}</span></TableCell>
                                        <TableCell>{t(`qnc.six_m.${d.category}`)}</TableCell><TableCell>{t(`qnc.severity.${d.severity}`)}</TableCell>
                                        {manager && <TableCell className="text-right">
                                            <IconButton icon={Trash2} label={t('qnc.settings.delete_defect', { code: d.code })}
                                                onClick={async () => { if (await confirmAction({ title: t('qnc.settings.delete_defect_q', { name: d.name }), description: t('qnc.settings.delete_defect_hint'), destructive: true })) del.mutate(d.id); }} />
                                        </TableCell>}
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
            {adding && <NewDefect onClose={() => setAdding(false)} onSaved={refresh} />}
        </Section>
    );
}

function Managers({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['qnc-managers', selectedOrgId], queryFn: qualityApi.managers, enabled: !!selectedOrgId });
    const [user, setUser] = useState<number | ''>('');
    const add = useMutation({ mutationFn: () => qualityApi.addManager(user as number), onSuccess: () => { setUser(''); qc.invalidateQueries({ queryKey: ['qnc-managers'] }); },
        onError: (e) => showApiError(e, t('qnc.settings.manager_failed')) });
    const del = useMutation({ mutationFn: qualityApi.removeManager, onSuccess: () => qc.invalidateQueries({ queryKey: ['qnc-managers'] }), onError: (e) => showApiError(e) });
    const remove = async (id: number, name: string) => { if (await confirmAction({ title: t('qnc.settings.remove_manager_q', { name }), destructive: true, confirmLabel: t('qnc.settings.remove') })) del.mutate(id); };
    return (
        <Section title={t('qnc.settings.managers')} description={t('qnc.settings.managers_help')}>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                <PeopleList people={(q.data ?? []).map((m) => ({ id: m.id, name: m.name, note: m.username }))} empty={t('qnc.settings.no_managers')}
                    removeLabel={(name) => t('qnc.settings.remove_manager', { name })} onRemove={admin ? (id, name) => void remove(id, name) : undefined}>
                    {admin && <>
                        <div className="w-full sm:w-64"><PersonSelect label={t('qnc.settings.new_manager')} value={user} onChange={setUser} allowNone={false} /></div>
                        <Button variant="outline" disabled={!user || add.isPending} onClick={() => add.mutate()}>{t('qnc.add')}</Button>
                    </>}
                </PeopleList>
            </QueryState>
        </Section>
    );
}

/** Impostazioni › Moduli › Qualità: the automatic NCs, due dates and
 * escalation, the defect catalog, the quality managers. */
export default function QualitySettingsPage() {
    const { t } = useTranslation();
    const role = useQualityRole();
    return (
        <div className="space-y-8">
            <SettingsPageHeader title={t('qnc.settings.title')} description={t('qnc.settings.help')} />
            <Rules admin={role.admin} />
            <DefectCatalog manager={role.manager} />
            <Managers admin={role.admin} />
        </div>
    );
}
