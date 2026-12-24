import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, PenLine, Plus, Save, UserCheck } from '@/components/icons';

import { complianceApi, type AccountPolicy, type ActionSetting, type AccessReview } from '@/api/compliance';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { fmtTime } from '@/lib/mesFormat';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/mes/common';
import SignaturesList from '@/components/compliance/SignaturesList';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';

function ActionsTab() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data, error, refetch } = useQuery({ queryKey: ['esign-actions'], queryFn: complianceApi.actions });
    const save = useMutation({
        mutationFn: (s: ActionSetting) => complianceApi.saveAction(s),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['esign-actions'] }); showApiSuccess(t('compliance.saved')); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    if (!data) return error ? <ErrorState error={error} onRetry={() => void refetch()} /> : <PageSkeleton variant="form" rows={4} />;
    const it = i18n.language.startsWith('it');
    return (
        <div className="space-y-3">
            <p className="text-sm text-muted-foreground">{t('compliance.actions.help')}</p>
            {data.actions.map((a) => {
                const s = data.settings.find((x) => x.action === a.key);
                if (!s) return null;
                const set = (p: Partial<ActionSetting>) => save.mutate({ ...s, ...p });
                return (
                    <div key={a.key} className="rounded-lg border p-3">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                            <div>
                                <div className="font-medium">{it ? a.name_it : a.name_en}</div>
                                <div className="font-mono text-xs text-muted-foreground">{a.key}</div>
                            </div>
                            <label className="flex items-center gap-2 text-sm">
                                {t('compliance.actions.required')}
                                <Switch checked={s.required} disabled={!isAdmin()} onCheckedChange={(v) => set({ required: v })} />
                            </label>
                        </div>
                        <div className="mt-2 flex flex-wrap items-center gap-4 text-sm">
                            {a.two_person_applies && (
                                <label className="flex items-center gap-2">
                                    <Switch checked={s.two_person} disabled={!isAdmin()} onCheckedChange={(v) => set({ two_person: v })} />
                                    {t('compliance.actions.two_person')}
                                </label>
                            )}
                            {a.key === 'recipe.load' && (
                                <label className="flex items-center gap-2">
                                    <Switch checked={!!s.require_release} disabled={!isAdmin()} onCheckedChange={(v) => set({ require_release: v })} />
                                    {t('compliance.actions.require_release')}
                                </label>
                            )}
                            <span className="text-muted-foreground">{t('compliance.actions.meanings')}:</span>
                            {data.meanings.map((m) => (
                                <label key={m} className="flex items-center gap-1">
                                    <input type="checkbox" disabled={!isAdmin()} checked={s.meanings.includes(m)}
                                        onChange={(e) => {
                                            const next = e.target.checked ? [...s.meanings, m] : s.meanings.filter((x) => x !== m);
                                            if (next.length) set({ meanings: next });
                                        }} />
                                    {t(`compliance.meaning.${m}`)}
                                </label>
                            ))}
                        </div>
                        {a.scoped && (
                            <div className="mt-2 flex items-center gap-2 text-sm">
                                <span className="text-muted-foreground">{t('compliance.actions.gxp_tags')}</span>
                                <Input className="h-8 max-w-xs" disabled={!isAdmin()} defaultValue={s.tag_ids.join(', ')} placeholder={t('compliance.actions.all_tags')}
                                    onBlur={(e) => {
                                        const ids = e.target.value.split(/[,\s]+/).filter(Boolean).map(Number).filter((n) => Number.isInteger(n) && n > 0);
                                        if (ids.join(',') !== s.tag_ids.join(',')) set({ tag_ids: ids });
                                    }} />
                            </div>
                        )}
                    </div>
                );
            })}
        </div>
    );
}

function PolicyTab() {
    const { data } = useQuery({ queryKey: ['esign-policy'], queryFn: complianceApi.accountPolicy });
    return data ? <PolicyForm key={JSON.stringify(data.policy)} initial={data.policy} sharedAccounts={data.shared_accounts} /> : null;
}

function PolicyForm({ initial, sharedAccounts }: { initial: AccountPolicy; sharedAccounts: { id: number; username: string }[] }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [p, setP] = useState<AccountPolicy>(initial);
    const [sharedId, setSharedId] = useState('');
    const save = useMutation({
        mutationFn: () => complianceApi.saveAccountPolicy(p),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['esign-policy'] }); showApiSuccess(t('compliance.saved')); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const shared = useMutation({
        mutationFn: ({ id, on }: { id: number; on: boolean }) => complianceApi.setShared(id, on),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['esign-policy'] }); setSharedId(''); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const num = (k: keyof AccountPolicy, label: string) => (
        <Field label={label}>
            <Input type="number" min={0} value={p[k] as number} onChange={(e) => setP({ ...p, [k]: Number(e.target.value) })} />
        </Field>
    );
    return (
        <div className="space-y-4">
            <div className="grid gap-3 md:grid-cols-3">
                {num('min_password_length', t('compliance.policy.min_length'))}
                {num('password_classes', t('compliance.policy.classes'))}
                {num('password_max_age_days', t('compliance.policy.max_age'))}
                {num('session_idle_minutes', t('compliance.policy.idle'))}
                {num('reauth_interval_minutes', t('compliance.policy.reauth'))}
                {num('access_review_days', t('compliance.policy.review_days'))}
            </div>
            <label className="flex items-center gap-2 text-sm">
                <Switch checked={p.forbid_shared_accounts} onCheckedChange={(v) => setP({ ...p, forbid_shared_accounts: v })} />
                {t('compliance.policy.forbid_shared')}
            </label>
            <Button className="gap-2" onClick={() => save.mutate()}><Save size={16} /> {t('common.save')}</Button>
            <div className="rounded-lg border p-3">
                <div className="mb-2 font-medium">{t('compliance.policy.shared_accounts')}</div>
                <p className="mb-2 text-sm text-muted-foreground">{t('compliance.policy.shared_help')}</p>
                <div className="flex flex-wrap gap-2">
                    {sharedAccounts.map((u) => (
                        <Badge key={u.id} variant="outline" className="gap-2">{u.username}
                            <button type="button" className="text-status-critical" onClick={() => shared.mutate({ id: u.id, on: false })}>×</button>
                        </Badge>
                    ))}
                </div>
                <div className="mt-2 flex gap-2">
                    <Input className="max-w-[10rem]" placeholder={t('compliance.policy.user_id')} value={sharedId} onChange={(e) => setSharedId(e.target.value)} />
                    <Button variant="outline" disabled={!Number(sharedId)} onClick={() => shared.mutate({ id: Number(sharedId), on: true })}>{t('compliance.policy.mark_shared')}</Button>
                </div>
            </div>
        </div>
    );
}

function ReviewsTab() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: list = [], isLoading: reviewsLoading, error: reviewsError, refetch: refetchReviews } = useQuery({ queryKey: ['esign-reviews'], queryFn: complianceApi.reviews });
    const [openId, setOpenId] = useState<number | null>(null);
    const [notes, setNotes] = useState('');
    const { data: review } = useQuery({ queryKey: ['esign-review', openId], queryFn: () => complianceApi.review(openId!), enabled: openId !== null });
    const refresh = () => qc.invalidateQueries({ queryKey: ['esign-reviews'] });
    const create = useMutation({ mutationFn: complianceApi.openReview, onSuccess: (r: AccessReview) => { refresh(); setOpenId(r.id); } });
    const sign = useMutation({
        mutationFn: () => complianceApi.signReview(openId!, notes),
        onSuccess: () => { refresh(); qc.invalidateQueries({ queryKey: ['esign-review', openId] }); showApiSuccess(t('compliance.reviews.signed')); },
        onError: (e) => showApiError(e, t('compliance.reviews.sign_failed')),
    });
    return (
        <div className="space-y-3">
            <div className="flex items-center justify-between">
                <p className="text-sm text-muted-foreground">{t('compliance.reviews.help')}</p>
                <Button variant="outline" className="gap-2" onClick={() => create.mutate()}><Plus size={16} /> {t('compliance.reviews.new')}</Button>
            </div>
            {reviewsLoading ? <PageSkeleton variant="table" rows={3} /> : reviewsError ? <ErrorState error={reviewsError} onRetry={() => void refetchReviews()} /> : list.length === 0 ? <EmptyState icon={UserCheck} title={t('compliance.reviews.empty')} description={t('vx.reviews.empty_hint')} /> : (
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>#</TableHead><TableHead>{t('compliance.reviews.opened')}</TableHead><TableHead>{t('compliance.reviews.due')}</TableHead>
                        <TableHead>{t('compliance.status')}</TableHead><TableHead>{t('compliance.reviews.by')}</TableHead>
                    </TableRow></TableHeader>
                    <TableBody>
                        {list.map((r) => {
                            const late = r.status === 'open' && new Date(r.due_at) < new Date();
                            return (
                                <TableRow key={r.id} className="cursor-pointer" onClick={() => { setNotes(''); setOpenId(r.id); }}>
                                    <TableCell>{r.id}</TableCell>
                                    <TableCell>{fmtTime(r.created_at)}</TableCell>
                                    <TableCell className={late ? 'text-status-critical' : ''}>{fmtTime(r.due_at)}</TableCell>
                                    <TableCell><StatusBadge tone={r.status === 'completed' ? 'good' : late ? 'critical' : 'warning'}>{t(`compliance.reviews.${r.status}`)}</StatusBadge></TableCell>
                                    <TableCell>{r.completed_by ? `${r.completed_by} — ${fmtTime(r.completed_at)}` : '—'}</TableCell>
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            )}
            <Dialog open={openId !== null} onOpenChange={(o) => { if (!o) setOpenId(null); }}>
                <DialogContent className="sm:max-w-3xl">
                    <DialogHeader><DialogTitle>{t('compliance.reviews.title', { id: openId })}</DialogTitle></DialogHeader>
                    {review && (
                        <div className="space-y-3">
                            <div className="max-h-80 overflow-auto rounded border">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('compliance.audit.user')}</TableHead><TableHead>{t('compliance.reviews.role')}</TableHead>
                                        <TableHead>{t('compliance.reviews.permissions')}</TableHead><TableHead>MFA</TableHead><TableHead>{t('compliance.reviews.last_login')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {review.snapshot?.map((u) => (
                                            <TableRow key={u.id}>
                                                <TableCell>{u.username} <span className="text-muted-foreground">{u.full_name}</span>
                                                    {u.shared_account && <StatusBadge tone="warning" className="ml-1">{t('compliance.reviews.shared')}</StatusBadge>}
                                                    {u.locked && <StatusBadge tone="neutral" className="ml-1">{t('compliance.reviews.locked')}</StatusBadge>}</TableCell>
                                                <TableCell>{u.role}</TableCell>
                                                <TableCell className="text-xs">{Object.entries(u.permissions ?? {}).filter(([, v]) => v).map(([k]) => k.replace(/^can_/, '')).join(', ') || '—'}</TableCell>
                                                <TableCell>{u.mfa ? '✓' : '—'}</TableCell>
                                                <TableCell>{fmtTime(u.last_login_at)}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                            <div className="font-mono text-xs text-muted-foreground">sha256 {review.snapshot_hash}</div>
                            {review.status === 'open' ? (
                                <Field label={t('compliance.reviews.notes')}><Textarea rows={2} value={notes} onChange={(e) => setNotes(e.target.value)} /></Field>
                            ) : <p className="text-sm">{review.notes}</p>}
                            <SignaturesList recordType="access_review" recordId={String(review.id)} />
                        </div>
                    )}
                    <DialogFooter>
                        {review?.status === 'open' && (
                            <Button className="gap-2" onClick={() => sign.mutate()} disabled={sign.isPending}><PenLine size={16} /> {t('compliance.reviews.sign')}</Button>
                        )}
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}

/** Electronic signatures: the list, the actions that need one, the account policy, the access reviews. */
const SignaturesPage = () => {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const download = async () => {
        try {
            saveBlob(await complianceApi.exportSignatures(), 'signatures.csv');
        } catch (e) {
            showApiError(e, t('compliance.audit.export_failed'));
        }
    };
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('compliance.signatures.title')}
                icon={PenLine}
                description={t('compliance.signatures.subtitle')}
                actions={<>
                <Button variant="outline" className="gap-2" onClick={download}><Download size={16} /> CSV</Button>
                </>}
            />
            <Tabs defaultValue="signatures">
                <TabsList className="flex-wrap">
                    <TabsTrigger value="signatures">{t('compliance.signatures.tab')}</TabsTrigger>
                    <TabsTrigger value="actions">{t('compliance.actions.tab')}</TabsTrigger>
                    {isAdmin() && <TabsTrigger value="policy">{t('compliance.policy.tab')}</TabsTrigger>}
                    {isAdmin() && <TabsTrigger value="reviews">{t('compliance.reviews.tab')}</TabsTrigger>}
                </TabsList>
                <TabsContent value="signatures"><SignaturesList /></TabsContent>
                <TabsContent value="actions"><ActionsTab /></TabsContent>
                {isAdmin() && <TabsContent value="policy"><PolicyTab /></TabsContent>}
                {isAdmin() && <TabsContent value="reviews"><ReviewsTab /></TabsContent>}
            </Tabs>
        </div>
    );
};

export default SignaturesPage;
