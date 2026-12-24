import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Minus, Package, Plus } from '@/components/icons';
import { toast } from 'sonner';
import { StatusBadge } from '@/components/ui/status-badge';
import { EmptyState } from '@/components/ui/empty-state';
import { TableStateRow } from '@/components/verticals/kit';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cmmsApi } from '@/api/buildings';

import { apiError, money, num } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';

// Spare parts and their stock: what the work orders take, what to reorder.

export default function CmmsPartsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const parts = useQuery({ queryKey: ['cmms-parts', selectedOrgId], queryFn: cmmsApi.parts, enabled: !!selectedOrgId });
    const [form, setForm] = useState({ code: '', name: '', unit: 'pz', stock: '0', min_stock: '0', unit_cost: '0' });
    const add = useMutation({
        mutationFn: () => cmmsApi.savePart({ code: form.code, name: form.name, unit: form.unit, stock: Number(form.stock),
            min_stock: Number(form.min_stock), unit_cost: Number(form.unit_cost) }),
        onSuccess: () => { setForm({ ...form, code: '', name: '' }); qc.invalidateQueries({ queryKey: ['cmms-parts'] }); },
        onError: e => toast.error(apiError(e)),
    });
    const stock = useMutation({
        mutationFn: (x: { id: number; delta: number }) => cmmsApi.adjustStock(x.id, x.delta),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['cmms-parts'] }),
        onError: e => toast.error(apiError(e)),
    });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const lang = i18n.language;
    const low = (parts.data ?? []).filter(p => p.low);
    const field = (k: keyof typeof form, label: string, type = 'text') => (
        <div><Label>{label}</Label><Input type={type} value={form[k]} onChange={e => setForm({ ...form, [k]: e.target.value })} /></div>
    );
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.cmms.parts_title')}
                icon={Package}
                description={t('vx.cmms.parts_help')}
                breadcrumbs={[{ label: t('bld.cmms.title'), to: '/cmms' }, { label: t('bld.cmms.parts_title') }]}
            />
            {low.length > 0 && (
                <p role="status" className="rounded-lg border-2 border-status-warning/60 bg-status-warning/10 p-3 text-sm font-medium">{t('vx.cmms.to_reorder', { count: low.length, names: low.map(p => p.name).join(', ') })}</p>
            )}
            <Card>
                <CardContent className="pt-4 space-y-3">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('bld.cmms.code')}</TableHead>
                                <TableHead>{t('bld.name')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.stock')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.min_stock')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.unit_cost')}</TableHead>
                                <TableHead />
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {(parts.isLoading || parts.error) && <TableStateRow colSpan={6} loading={parts.isLoading} error={parts.error} onRetry={() => void parts.refetch()} />}
                            {parts.data?.length === 0 && <TableRow><TableCell colSpan={6}><EmptyState icon={Package} title={t('vx.cmms.no_parts')} description={t('vx.cmms.no_parts_hint')} className="py-6" /></TableCell></TableRow>}
                            {(parts.data ?? []).map(p => (
                                <TableRow key={p.id}>
                                    <TableCell className="font-mono text-xs">{p.code}</TableCell>
                                    <TableCell className="font-medium">{p.name}{p.low && <StatusBadge tone="warning" className="ml-2">{t('bld.cmms.reorder')}</StatusBadge>}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(p.stock, lang, 2)} {p.unit}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(p.min_stock, lang, 2)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{money(p.unit_cost, lang)}</TableCell>
                                    <TableCell className="text-right">
                                        {isAdmin && (
                                            <span className="flex justify-end gap-1">
                                                <Button size="sm" variant="ghost" onClick={() => stock.mutate({ id: p.id, delta: -1 })} aria-label={t('vx.cmms.stock_minus', { name: p.name })}><Minus className="size-4" /></Button>
                                                <Button size="sm" variant="ghost" onClick={() => stock.mutate({ id: p.id, delta: 1 })} aria-label={t('vx.cmms.stock_plus', { name: p.name })}><Plus className="size-4" /></Button>
                                            </span>
                                        )}
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                    {isAdmin && (
                        <div className="space-y-2 border-t pt-3"><h3 className="text-sm font-semibold">{t('vx.cmms.add_part')}</h3>
                        <div className="grid grid-cols-2 md:grid-cols-8 gap-2 items-end text-sm">
                            {field('code', t('bld.cmms.code'))}
                            <div className="md:col-span-2">{field('name', t('bld.name'))}</div>
                            {field('unit', t('bld.cmms.unit'))}
                            {field('stock', t('bld.cmms.stock'), 'number')}
                            {field('unit_cost', t('bld.cmms.unit_cost'), 'number')}
                            {field('min_stock', t('bld.cmms.min_stock'), 'number')}
                            <Button onClick={() => add.mutate()} disabled={!form.code || !form.name} aria-label={t('vx.cmms.add_part')}><Plus className="size-4" /></Button>
                        </div></div>
                    )}
                </CardContent>
            </Card>
        </div>
    );
}
