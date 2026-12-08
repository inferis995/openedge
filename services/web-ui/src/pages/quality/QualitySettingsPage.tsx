import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ClipboardX, Plus, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { qualityApi, SEVERITIES, SIX_M, type Defect, type QualitySettings, type Severity, type SixM } from '@/api/qualityNc';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Section } from '@/components/verticals/kit';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { PersonSelect } from '@/components/quality/common';
import { useQualityRole } from '@/components/quality/hooks';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useNavigationStore } from '@/stores/useNavigationStore';

function Toggle({ id, label, hint, checked, onChange, disabled }: { id: string; label: string; hint?: string; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }) {
    return (
        <div className="flex items-start justify-between gap-4 rounded-md border p-3">
            <div><Label htmlFor={id}>{label}</Label>{hint && <p className="text-xs text-muted-foreground">{hint}</p>}</div>
            <Switch id={id} checked={checked} onCheckedChange={onChange} disabled={disabled} />
        </div>
    );
}

function SettingsForm({ admin }: { admin: boolean }) {
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['qnc-settings', selectedOrgId], queryFn: qualityApi.settings, enabled: !!selectedOrgId });
    return (
        <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()} skeleton="form">
            {q.data && <SettingsFields key={q.dataUpdatedAt} initial={q.data} admin={admin} />}
        </QueryState>
    );
}

function SettingsFields({ initial, admin }: { initial: QualitySettings; admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [s, setS] = useState<QualitySettings>(initial);
    const save = useMutation({
        mutationFn: () => qualityApi.saveSettings(s),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['qnc-settings'] }); toast.success(t('qnc.saved')); },
        onError: (e) => showApiError(e, t('qnc.settings.save_failed')),
    });
    return (
        <>
            {s && (
                <div className="space-y-3">
                    <div className="grid gap-2 md:grid-cols-2">
                        <Toggle id="q-auto-spc" label={t('qnc.settings.auto_spc')} hint={t('qnc.settings.auto_spc_hint')} checked={s.auto_spc} disabled={!admin} onChange={(v) => setS({ ...s, auto_spc: v })} />
                        <Toggle id="q-auto-sample" label={t('qnc.settings.auto_sample')} hint={t('qnc.settings.auto_sample_hint')} checked={s.auto_sample_failed} disabled={!admin} onChange={(v) => setS({ ...s, auto_sample_failed: v })} />
                        <Toggle id="q-auto-lot" label={t('qnc.settings.auto_lot')} hint={t('qnc.settings.auto_lot_hint')} checked={s.auto_lot_quarantine} disabled={!admin} onChange={(v) => setS({ ...s, auto_lot_quarantine: v })} />
                        <Toggle id="q-quarantine" label={t('qnc.settings.quarantine_on_open')} hint={t('qnc.settings.quarantine_on_open_hint')} checked={s.quarantine_on_open} disabled={!admin} onChange={(v) => setS({ ...s, quarantine_on_open: v })} />
                        <Toggle id="q-two" label={t('qnc.settings.two_person')} hint={t('qnc.settings.two_person_hint')} checked={s.two_person} disabled={!admin} onChange={(v) => setS({ ...s, two_person: v })} />
                    </div>
                    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                        <div className="grid gap-1"><Label htmlFor="q-sev">{t('qnc.settings.auto_severity')}</Label>
                            <select id="q-sev" disabled={!admin} className="h-10 rounded-md border border-input bg-background px-3 text-sm" value={s.auto_severity} onChange={(e) => setS({ ...s, auto_severity: e.target.value as Severity })}>
                                {SEVERITIES.map((x) => <option key={x} value={x}>{t(`qnc.severity.${x}`)}</option>)}
                            </select></div>
                        {SEVERITIES.map((x) => (
                            <div key={x} className="grid gap-1"><Label htmlFor={`q-due-${x}`}>{t('qnc.settings.due_days', { severity: t(`qnc.severity.${x}`) })}</Label>
                                <Input id={`q-due-${x}`} type="number" min={0} max={365} disabled={!admin} value={s.due_days[x] ?? 0}
                                    onChange={(e) => setS({ ...s, due_days: { ...s.due_days, [x]: Number(e.target.value) || 0 } })} /></div>
                        ))}
                        <div className="grid gap-1"><Label htmlFor="q-esc">{t('qnc.settings.escalate')}</Label>
                            <Input id="q-esc" type="number" min={0} max={90} disabled={!admin} value={s.escalate_after_days} onChange={(e) => setS({ ...s, escalate_after_days: Number(e.target.value) || 0 })} /></div>
                        <div className="grid gap-1"><Label htmlFor="q-eff">{t('qnc.capa.effectiveness_days')}</Label>
                            <Input id="q-eff" type="number" min={0} max={730} disabled={!admin} value={s.effectiveness_days} onChange={(e) => setS({ ...s, effectiveness_days: Number(e.target.value) || 0 })} /></div>
                        <div className="grid gap-1"><Label htmlFor="q-cur">{t('qnc.settings.currency')}</Label>
                            <Input id="q-cur" maxLength={3} disabled={!admin} value={s.currency} onChange={(e) => setS({ ...s, currency: e.target.value.toUpperCase() })} /></div>
                        <div className="grid gap-1"><Label htmlFor="q-kb">{t('qnc.settings.attachment_kb')}</Label>
                            <Input id="q-kb" type="number" min={64} max={20480} disabled={!admin} value={s.attachment_max_kb} onChange={(e) => setS({ ...s, attachment_max_kb: Number(e.target.value) || 0 })} /></div>
                    </div>
                    {admin && <div className="flex justify-end"><Button disabled={save.isPending} onClick={() => save.mutate()}>{t('qnc.save')}</Button></div>}
                </div>
            )}
        </>
    );
}

function DefectCatalog({ manager }: { manager: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['qnc-defects-all', selectedOrgId], queryFn: () => qualityApi.defects(true), enabled: !!selectedOrgId });
    const [draft, setDraft] = useState<Partial<Defect>>({ category: 'method', severity: 'major' });
    const refresh = () => { qc.invalidateQueries({ queryKey: ['qnc-defects-all'] }); qc.invalidateQueries({ queryKey: ['qnc-defects'] }); };
    const save = useMutation({
        mutationFn: (d: Partial<Defect>) => qualityApi.saveDefect(d),
        onSuccess: () => { setDraft({ category: 'method', severity: 'major' }); refresh(); },
        onError: (e) => showApiError(e, t('qnc.settings.defect_failed')),
    });
    const seed = useMutation({ mutationFn: qualityApi.seedDefects, onSuccess: (r) => { toast.success(t('qnc.settings.seeded', { count: r.added })); refresh(); } });
    const del = useMutation({ mutationFn: qualityApi.deleteDefect, onSuccess: (r) => { if (r.deactivated) toast.info(t('qnc.settings.deactivated')); refresh(); } });
    const sel = 'h-10 rounded-md border border-input bg-background px-2 text-sm';
    return (
        <Section title={t('qnc.settings.catalog')} description={t('qnc.settings.catalog_help')}
            actions={manager ? <Button size="sm" variant="outline" disabled={seed.isPending} onClick={() => seed.mutate()}>{t('qnc.settings.seed')}</Button> : undefined}>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader><TableRow><TableHead>{t('qnc.settings.code')}</TableHead><TableHead>{t('qnc.settings.name')}</TableHead>
                            <TableHead>{t('qnc.settings.category')}</TableHead><TableHead>{t('qnc.severity_field')}</TableHead><TableHead /></TableRow></TableHeader>
                        <TableBody>
                            {(q.data ?? []).map((d) => (
                                <TableRow key={d.id} className={d.active ? '' : 'opacity-60'}>
                                    <TableCell className="font-mono text-xs">{d.code}</TableCell><TableCell>{d.name}{!d.active && ` (${t('qnc.settings.inactive')})`}</TableCell>
                                    <TableCell>{t(`qnc.six_m.${d.category}`)}</TableCell><TableCell>{t(`qnc.severity.${d.severity}`)}</TableCell>
                                    <TableCell className="text-right">{manager && (
                                        <Button size="icon" variant="ghost" aria-label={t('qnc.settings.delete_defect', { code: d.code })}
                                            onClick={async () => { if (await confirmAction({ title: t('qnc.settings.delete_defect', { code: d.code }), destructive: true })) del.mutate(d.id); }}>
                                            <Trash2 className="h-4 w-4" aria-hidden /></Button>)}</TableCell>
                                </TableRow>
                            ))}
                            {manager && (
                                <TableRow>
                                    <TableCell><Input aria-label={t('qnc.settings.code')} className="w-24" value={draft.code ?? ''} onChange={(e) => setDraft({ ...draft, code: e.target.value.toUpperCase() })} /></TableCell>
                                    <TableCell><Input aria-label={t('qnc.settings.name')} value={draft.name ?? ''} onChange={(e) => setDraft({ ...draft, name: e.target.value })} /></TableCell>
                                    <TableCell><select aria-label={t('qnc.settings.category')} className={sel} value={draft.category} onChange={(e) => setDraft({ ...draft, category: e.target.value as SixM })}>
                                        {SIX_M.map((m) => <option key={m} value={m}>{t(`qnc.six_m.${m}`)}</option>)}</select></TableCell>
                                    <TableCell><select aria-label={t('qnc.severity_field')} className={sel} value={draft.severity} onChange={(e) => setDraft({ ...draft, severity: e.target.value as Severity })}>
                                        {SEVERITIES.map((m) => <option key={m} value={m}>{t(`qnc.severity.${m}`)}</option>)}</select></TableCell>
                                    <TableCell className="text-right"><Button size="sm" className="gap-1" disabled={!draft.code || !draft.name || save.isPending} onClick={() => save.mutate(draft)}>
                                        <Plus className="h-4 w-4" aria-hidden />{t('qnc.add')}</Button></TableCell>
                                </TableRow>
                            )}
                        </TableBody>
                    </Table>
                </div>
            </QueryState>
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
    const del = useMutation({ mutationFn: qualityApi.removeManager, onSuccess: () => qc.invalidateQueries({ queryKey: ['qnc-managers'] }) });
    return (
        <Section title={t('qnc.settings.managers')} description={t('qnc.settings.managers_help')}>
            <ul className="space-y-1">
                {(q.data ?? []).map((m) => (
                    <li key={m.id} className="flex items-center justify-between rounded-md border px-3 py-2 text-sm">{m.name} <span className="text-muted-foreground">({m.username})</span>
                        {admin && <Button size="icon" variant="ghost" aria-label={t('qnc.settings.remove_manager', { name: m.name })} onClick={() => del.mutate(m.id)}><Trash2 className="h-4 w-4" aria-hidden /></Button>}</li>
                ))}
                {(q.data ?? []).length === 0 && <li className="text-sm text-muted-foreground">{t('qnc.settings.no_managers')}</li>}
            </ul>
            {admin && (
                <div className="flex max-w-md gap-2"><PersonSelect value={user} onChange={setUser} allowNone={false} />
                    <Button disabled={!user || add.isPending} onClick={() => add.mutate()}>{t('qnc.add')}</Button></div>
            )}
        </Section>
    );
}

/** Impostazioni › Moduli › Qualità: the automatic NCs, due dates and
 * escalation, the defect catalog, the quality managers. */
export default function QualitySettingsPage() {
    const { t } = useTranslation();
    const role = useQualityRole();
    return (
        <div className="space-y-6">
            <PageHeader title={t('qnc.settings.title')} icon={ClipboardX} description={t('qnc.settings.help')} />
            <Section title={t('qnc.settings.rules')}><SettingsForm admin={role.admin} /></Section>
            <DefectCatalog manager={role.manager} />
            <Managers admin={role.admin} />
        </div>
    );
}
