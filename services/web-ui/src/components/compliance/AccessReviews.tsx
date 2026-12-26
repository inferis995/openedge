import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { UserCheck } from '@/components/icons';

import { complianceApi, type AccessReview, type UserAccess } from '@/api/compliance';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { ErrorState, PageSkeleton, QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fmtDay } from '@/lib/mesFormat';
import Hash from './Hash';
import SignaturesList from './SignaturesList';
import { stamp } from './stamp';

const None = () => <span className="text-muted-foreground">–</span>;

/** The periodic look at who can do what, signed off by an administrator. */
export default function AccessReviews() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['esign-reviews'], queryFn: complianceApi.reviews });
    const list = data ?? [];
    const [openId, setOpenId] = useState<number | null>(null);
    const [notes, setNotes] = useState('');
    const review = useQuery({ queryKey: ['esign-review', openId], queryFn: () => complianceApi.review(openId!), enabled: openId !== null });
    const r = review.data;
    const refresh = () => qc.invalidateQueries({ queryKey: ['esign-reviews'] });
    const show = (id: number) => { setNotes(''); setOpenId(id); };
    const create = useMutation({ mutationFn: complianceApi.openReview, onSuccess: (n: AccessReview) => { refresh(); show(n.id); }, onError: (e) => showApiError(e, t('compliance.reviews.open_failed')) });
    const sign = useMutation({
        mutationFn: () => complianceApi.signReview(openId!, notes),
        onSuccess: () => { refresh(); qc.invalidateQueries({ queryKey: ['esign-review', openId] }); qc.invalidateQueries({ queryKey: ['esign-signatures'] }); showApiSuccess(t('compliance.reviews.signed')); },
        onError: (e) => showApiError(e, t('compliance.reviews.sign_failed')),
    });
    const role = (u: UserAccess) => (u.role === 'admin' ? t('nav.admin_role') : u.role === 'assessor' ? t('asm.role_assessor') : u.role === 'user' ? t('nav.user_role') : u.role);
    const permissions = (u: UserAccess) => Object.entries(u.permissions ?? {}).filter(([, v]) => v).map(([k]) => t(`settingsUx.perm.${k}.title`, { defaultValue: k.replace(/^can_/, '') })).join(', ');
    const open = <Button variant="outline" onClick={() => create.mutate()} disabled={create.isPending}>{t('compliance.reviews.new')}</Button>;
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <p className="max-w-[80ch] text-sm text-muted-foreground">{t('compliance.reviews.help')}</p>
                {list.length > 0 && open}
            </div>
            <QueryState isLoading={isLoading} error={data ? undefined : error} onRetry={() => void refetch()}>
                <div className="rounded-lg border bg-card">
                    {list.length === 0 ? <EmptyState icon={UserCheck} title={t('compliance.reviews.empty')} description={t('vx.reviews.empty_hint')} action={open} /> : (
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead className="w-16 text-right">{t('compliance.audit.seq')}</TableHead><TableHead>{t('compliance.reviews.opened')}</TableHead><TableHead>{t('compliance.reviews.due')}</TableHead>
                                <TableHead>{t('compliance.status')}</TableHead><TableHead>{t('compliance.reviews.by')}</TableHead><TableHead>{t('compliance.reviews.at')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {list.map((x) => {
                                    const late = x.status === 'open' && new Date(x.due_at) < new Date();
                                    return (
                                        <TableRow key={x.id} className="cursor-pointer" onClick={() => show(x.id)}>
                                            <TableCell className="text-right"><button type="button" className="font-medium hover:underline" aria-label={t('compliance.reviews.title', { id: x.id })} onClick={() => show(x.id)}>{x.id}</button></TableCell>
                                            <TableCell>{stamp(x.created_at)}</TableCell>
                                            <TableCell>{fmtDay(x.due_at)}</TableCell>
                                            <TableCell><StatusBadge tone={x.status === 'completed' ? 'good' : late ? 'critical' : 'info'}>{late ? t('compliance.reviews.late') : t(`compliance.reviews.${x.status}`)}</StatusBadge></TableCell>
                                            <TableCell>{x.completed_by || <None />}</TableCell>
                                            <TableCell>{x.completed_at ? stamp(x.completed_at) : <None />}</TableCell>
                                        </TableRow>
                                    );
                                })}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
            <Dialog open={openId !== null} onOpenChange={(o) => { if (!o) setOpenId(null); }}>
                <DialogContent className="sm:max-w-4xl">
                    <DialogHeader>
                        <DialogTitle>{t('compliance.reviews.title', { id: openId })}</DialogTitle>
                        <DialogDescription>{t('compliance.reviews.what')}</DialogDescription>
                    </DialogHeader>
                    {!r ? (review.error ? <ErrorState error={review.error} onRetry={() => void review.refetch()} /> : <PageSkeleton variant="table" rows={3} />) : (
                        <div className="min-w-0 space-y-4">
                            <div className="rounded-lg border">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('compliance.audit.user')}</TableHead><TableHead>{t('compliance.reviews.role')}</TableHead>
                                        <TableHead>{t('compliance.reviews.permissions')}</TableHead><TableHead>MFA</TableHead><TableHead>{t('compliance.reviews.last_login')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {r.snapshot?.map((u) => (
                                            <TableRow key={u.id}>
                                                <TableCell>
                                                    <div>
                                                        <span className="block font-medium">{u.full_name || u.username}</span>
                                                        <span className="block text-xs text-muted-foreground">{u.username}</span>
                                                        {u.shared_account && <StatusBadge tone="warning">{t('compliance.reviews.shared')}</StatusBadge>}
                                                        {u.locked && <StatusBadge tone="neutral">{t('compliance.reviews.locked')}</StatusBadge>}
                                                    </div>
                                                </TableCell>
                                                <TableCell>{role(u)}</TableCell>
                                                <TableCell>{u.role === 'admin' ? t('compliance.reviews.all_permissions') : permissions(u) || <None />}</TableCell>
                                                <TableCell>{u.mfa ? t('common.yes') : t('common.no')}</TableCell>
                                                <TableCell className="whitespace-nowrap">{u.last_login_at ? stamp(u.last_login_at) : <None />}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                            <div className="text-sm"><p className="text-xs text-muted-foreground">{t('compliance.reviews.hash')}</p><Hash value={r.snapshot_hash} full /></div>
                            {r.status === 'open' ? (
                                <Field label={t('compliance.reviews.notes')} htmlFor="review-notes" optional><Textarea id="review-notes" rows={2} value={notes} onChange={(e) => setNotes(e.target.value)} /></Field>
                            ) : r.notes && <div className="text-sm"><p className="text-xs text-muted-foreground">{t('compliance.reviews.notes')}</p><p>{r.notes}</p></div>}
                            <SignaturesList recordType="access_review" recordId={String(r.id)} compact />
                        </div>
                    )}
                    {r?.status === 'open' && (
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setOpenId(null)}>{t('common.close')}</Button>
                            <Button onClick={() => sign.mutate()} disabled={sign.isPending}>{t('compliance.reviews.sign')}</Button>
                        </DialogFooter>
                    )}
                </DialogContent>
            </Dialog>
        </div>
    );
}
