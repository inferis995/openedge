import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Fingerprint } from '@/components/icons';

import { complianceApi, type Proof, type ProofCheck, type TagGroup } from '@/api/compliance';
import { useOrgTags } from '@/components/automation/useOrgTags';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fmtDay } from '@/lib/mesFormat';
import Hash from './Hash';
import TabIntro from './TabIntro';
import { stamp } from './stamp';

/** One signed fingerprint a day of the history: whether that day still is what it was. */
export default function IntegrityProofs({ groups }: { groups: TagGroup[] }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { data: tags = [] } = useOrgTags();
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['ret-proofs'], queryFn: complianceApi.proofs });
    // The server closes its days in UTC.
    const [yesterday] = useState(() => new Date(Date.now() - 86_400_000).toISOString().slice(0, 10));
    const [day, setDay] = useState(yesterday);
    const [checks, setChecks] = useState<Record<number, ProofCheck>>({});
    const compute = useMutation({
        mutationFn: () => complianceApi.computeProofs(day),
        onSuccess: (r) => { qc.invalidateQueries({ queryKey: ['ret-proofs'] }); showApiSuccess(t('compliance.proofs.made', { count: r.length })); },
        onError: (e) => showApiError(e, t('compliance.proofs.compute_failed')),
    });
    const verify = useMutation({
        mutationFn: (id: number) => complianceApi.verifyProof(id),
        onSuccess: (c, id) => setChecks((s) => ({ ...s, [id]: c })),
        onError: (e) => showApiError(e, t('compliance.proofs.verify_failed')),
    });
    const groupName = (p: Proof) => {
        const id = Number(p.group_key.replace(/^group:/, ''));
        return p.group_key === 'all' ? t('compliance.retention.all_tags') : groups.find((g) => g.id === id)?.name ?? p.group_key;
    };
    const tagName = (id: number) => { const tg = tags.find((x) => x.id === id); return tg?.alias || tg?.code || t('auto.tag_n', { id }); };
    const answer = (c: ProofCheck) => (c.ok
        ? <StatusBadge tone="good">{t('compliance.proofs.ok')}</StatusBadge>
        : <div className="space-y-1"><StatusBadge tone="critical">{c.changed_tags.length ? t('compliance.proofs.changed', { tags: c.changed_tags.map(tagName).join(', ') }) : t('compliance.proofs.not_ok')}</StatusBadge>{c.details?.map((x) => <span key={x} className="block text-xs text-muted-foreground">{x}</span>)}</div>);
    return (
        <div className="space-y-4">
            <TabIntro text={t('compliance.proofs.help')} />
            <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); if (day) compute.mutate(); }}>
                <Field label={t('compliance.proofs.day_utc')} htmlFor="proof-day"><Input id="proof-day" type="date" className="w-44" value={day} max={yesterday} onChange={(e) => setDay(e.target.value)} /></Field>
                <Button type="submit" variant="outline" disabled={!day || compute.isPending}>{t('compliance.proofs.compute')}</Button>
            </form>
            <QueryState isLoading={isLoading} error={list.length ? undefined : error} onRetry={() => void refetch()}>
                <div className="rounded-lg border bg-card">
                    {list.length === 0 ? <EmptyState icon={Fingerprint} title={t('compliance.proofs.empty')} description={t('compliance.proofs.empty_hint')} /> : (
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('compliance.proofs.day')}</TableHead><TableHead>{t('compliance.retention.group')}</TableHead><TableHead className="text-right">{t('compliance.groups.count')}</TableHead>
                                <TableHead className="text-right">{t('compliance.proofs.rows')}</TableHead><TableHead>{t('compliance.proofs.computed')}</TableHead><TableHead>{t('compliance.archives.sha')}</TableHead><TableHead>{t('compliance.proofs.check')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {list.map((p) => (
                                    <TableRow key={p.id}>
                                        <TableCell className="font-medium sm:whitespace-nowrap">{fmtDay(p.day)}</TableCell>
                                        <TableCell>{groupName(p)}</TableCell>
                                        <TableCell className="text-right">{p.tags}</TableCell>
                                        <TableCell className="text-right">{p.rows.toLocaleString(i18n.language)}</TableCell>
                                        <TableCell className="sm:whitespace-nowrap">{stamp(p.computed_at)}</TableCell>
                                        <TableCell><Hash value={p.digest} /></TableCell>
                                        <TableCell aria-live="polite">{checks[p.id] ? answer(checks[p.id]) : <Button size="sm" variant="outline" disabled={verify.isPending} onClick={() => verify.mutate(p.id)}>{t('compliance.proofs.verify')}</Button>}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
        </div>
    );
}
