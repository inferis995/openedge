import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ListTree, Plus } from '@/components/icons';
import { areasApi } from '@/api/areas';
import { mesApi, PRODUCTION_ROLES, type ProductionRole, type ScrapReason } from '@/api/mes';
import { PersonSelect } from '@/components/quality/common';
import { PeopleList } from '@/components/quality/settingsParts';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Field } from '@/components/mes/common';
import { Section } from '@/components/verticals/kit';
import { useProductionAccess } from '@/hooks/useProductionAccess';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';

const CATEGORIES: ScrapReason['category'][] = ['man', 'machine', 'method', 'material', 'measurement', 'environment'];

/** Impostazioni › Moduli › Produzione: why pieces are scrapped, who may do what. */
export default function ProductionSettingsPage() {
    const { t } = useTranslation();
    const admin = useAuthStore().isAdmin();
    const { manageAll } = useProductionAccess();
    return (
        <div className="space-y-8">
            <SettingsPageHeader title={t('prod.settings.title')} description={t('prod.settings.help')} />
            <ScrapReasons edit={manageAll} />
            <Roles admin={admin} />
        </div>
    );
}

function ScrapReasons({ edit }: { edit: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const q = useQuery({ queryKey: ['mes-scrap-reasons', 'all'], queryFn: () => mesApi.scrapReasons(true) });
    const [form, setForm] = useState<Partial<ScrapReason> | null>(null);
    const refresh = () => void qc.invalidateQueries({ queryKey: ['mes-scrap-reasons'] });
    const save = useMutation({ mutationFn: mesApi.saveScrapReason, onSuccess: () => { refresh(); setForm(null); }, onError: (e) => showApiError(e, t('mes.downtime.reason_failed')) });
    const seed = useMutation({ mutationFn: mesApi.seedScrapReasons, onSuccess: refresh, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: mesApi.deleteScrapReason, onSuccess: refresh, onError: (e) => showApiError(e) });
    const rows = q.data ?? [];
    const add = () => setForm({ category: 'method', severity: 'major', active: true });
    return (
        <Section title={t('prod.settings.reasons')} description={t('prod.settings.reasons_help')}
            actions={edit && rows.length > 0 ? <Button variant="outline" onClick={add}><Plus size={16} /> {t('mes.downtime.new_reason')}</Button> : undefined}>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? (
                    <EmptyState className="rounded-lg border bg-card" icon={ListTree} title={t('prod.settings.no_reasons')} description={t('prod.settings.no_reasons_hint')}
                        action={edit ? <div className="flex flex-wrap justify-center gap-2">
                            <Button disabled={seed.isPending} onClick={() => seed.mutate()}>{t('mes.downtime.seed')}</Button>
                            <Button variant="outline" onClick={add}><Plus size={16} /> {t('mes.downtime.new_reason')}</Button>
                        </div> : undefined} />
                ) : (
                    <div className="overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent">
                        <Table>
                            <TableHeader><TableRow><TableHead>{t('mes.downtime.name')}</TableHead><TableHead>{t('mes.downtime.code')}</TableHead><TableHead>{t('prod.settings.cause')}</TableHead>
                                {edit && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}</TableRow></TableHeader>
                            <TableBody>
                                {rows.map((r) => (
                                    <TableRow key={r.id}>
                                        <TableCell className="font-medium"><span>{r.name}{!r.active && <Badge variant="muted" className="ml-2">{t('prod.settings.off')}</Badge>}</span></TableCell>
                                        <TableCell>{r.code}</TableCell>
                                        <TableCell>{t(`prod.settings.causes.${r.category}`)}</TableCell>
                                        {edit && <TableCell><RowActions label={r.name} actions={[
                                            { id: 'edit', label: t('common.edit'), onSelect: () => setForm(r) },
                                            { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: async () => {
                                                if (await confirmAction({ title: t('prod.settings.delete_reason', { name: r.name }), description: t('prod.settings.delete_reason_hint'), destructive: true })) del.mutate(r.id);
                                            } },
                                        ]} /></TableCell>}
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
            <Dialog open={!!form} onOpenChange={(o) => !o && setForm(null)}>
                <DialogContent className="max-w-md">
                    <DialogHeader><DialogTitle>{t(form?.id ? 'mes.downtime.edit_reason' : 'mes.downtime.new_reason')}</DialogTitle></DialogHeader>
                    {form && <div className="space-y-4">
                        <Field label={t('mes.downtime.name')}><Input maxLength={120} value={form.name ?? ''} onChange={(e) => setForm({ ...form, name: e.target.value })} /></Field>
                        <Field label={t('mes.downtime.code')}><Input maxLength={40} value={form.code ?? ''} onChange={(e) => setForm({ ...form, code: e.target.value })} /></Field>
                        <Field label={t('prod.settings.cause')}><NativeSelect value={form.category} onChange={(e) => setForm({ ...form, category: e.target.value as ScrapReason['category'] })}>
                            {CATEGORIES.map((c) => <option key={c} value={c}>{t(`prod.settings.causes.${c}`)}</option>)}</NativeSelect></Field>
                        <div className="flex items-center gap-3"><Switch id="scrap-reason-active" checked={form.active !== false} onCheckedChange={(v) => setForm({ ...form, active: v })} />
                            <Label htmlFor="scrap-reason-active" className="font-normal">{t('vx.reasons.active_hint')}</Label></div>
                    </div>}
                    <DialogFooter><Button variant="outline" onClick={() => setForm(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!form?.name?.trim() || !form?.code?.trim() || save.isPending} onClick={() => { if (form) save.mutate(form); }}>{t('common.save')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        </Section>
    );
}

function Roles({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const q = useQuery({ queryKey: ['production-roles'], queryFn: mesApi.productionRoles });
    const areas = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll(), enabled: admin });
    const [user, setUser] = useState<number | ''>('');
    const [role, setRole] = useState<ProductionRole>('production_manager');
    const [area, setArea] = useState<number | ''>('');
    const refresh = () => void qc.invalidateQueries({ queryKey: ['production-roles'] });
    const add = useMutation({ mutationFn: () => mesApi.addProductionRole(Number(user), role, area || undefined), onSuccess: () => { setUser(''); setArea(''); refresh(); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: mesApi.removeProductionRole, onSuccess: refresh, onError: (e) => showApiError(e) });
    return (
        <Section title={t('prod.settings.roles')} description={t('prod.settings.roles_help')}>
            <dl className="mb-4 grid max-w-[90ch] gap-x-4 gap-y-1 text-sm sm:grid-cols-[14rem_minmax(0,1fr)]">
                {(['operator', ...PRODUCTION_ROLES] as const).map((r) => <div key={r} className="contents"><dt className="font-medium">{t(`prod.settings.role.${r}`)}</dt><dd className="text-muted-foreground max-sm:mb-2">{t(`prod.settings.role_does.${r}`)}</dd></div>)}
            </dl>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                <PeopleList people={(q.data ?? []).map((x) => ({ id: x.id, name: x.name, note: `${t(`prod.settings.role.${x.role}`)}, ${x.area || t('prod.settings.everywhere')}` }))}
                    empty={t('prod.settings.no_roles')} removeLabel={(name) => t('prod.settings.remove_role', { name })}
                    onRemove={admin ? async (id, name) => { if (await confirmAction({ title: t('prod.settings.remove_role', { name }), destructive: true })) del.mutate(id); } : undefined}>
                    {admin && <>
                        <div className="w-full sm:w-56"><PersonSelect label={t('prod.settings.person')} value={user} onChange={setUser} allowNone={false} /></div>
                        <NativeSelect className="max-sm:w-full" aria-label={t('prod.settings.role_label')} value={role} onChange={(e) => setRole(e.target.value as ProductionRole)}>
                            {PRODUCTION_ROLES.map((r) => <option key={r} value={r}>{t(`prod.settings.role.${r}`)}</option>)}</NativeSelect>
                        <NativeSelect className="max-sm:w-full" aria-label={t('common.area')} value={area} onChange={(e) => setArea(e.target.value ? Number(e.target.value) : '')}>
                            <option value="">{t('lab.settings.whole_org')}</option>{(areas.data ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</NativeSelect>
                        <Button variant="outline" disabled={!user || add.isPending} onClick={() => add.mutate()}>{t('common.add')}</Button>
                    </>}
                </PeopleList>
            </QueryState>
        </Section>
    );
}
