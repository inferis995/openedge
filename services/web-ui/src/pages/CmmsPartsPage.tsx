import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Minus, Plus } from 'lucide-react';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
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
    const field = (k: keyof typeof form, label: string, type = 'text') => (
        <div><Label>{label}</Label><Input type={type} value={form[k]} onChange={e => setForm({ ...form, [k]: e.target.value })} /></div>
    );
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.cmms.parts_title')}
            />
            <Card>
                <CardContent className="pt-4 space-y-3">
                    {isAdmin && (
                        <div className="grid grid-cols-2 md:grid-cols-7 gap-2 items-end text-sm">
                            {field('code', t('bld.cmms.code'))}
                            <div className="md:col-span-2">{field('name', t('bld.name'))}</div>
                            {field('unit', t('bld.cmms.unit'))}
                            {field('stock', t('bld.cmms.stock'), 'number')}
                            {field('unit_cost', t('bld.cmms.unit_cost'), 'number')}
                            <Button onClick={() => add.mutate()} disabled={!form.code || !form.name}><Plus className="h-4 w-4" /></Button>
                        </div>
                    )}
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
                            {(parts.data ?? []).map(p => (
                                <TableRow key={p.id}>
                                    <TableCell className="font-mono text-xs">{p.code}</TableCell>
                                    <TableCell>{p.name}{p.low && <Badge variant="destructive" className="ml-2">{t('bld.cmms.reorder')}</Badge>}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(p.stock, lang, 2)} {p.unit}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(p.min_stock, lang, 2)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{money(p.unit_cost, lang)}</TableCell>
                                    <TableCell className="text-right">
                                        {isAdmin && (
                                            <span className="flex justify-end gap-1">
                                                <Button size="sm" variant="ghost" onClick={() => stock.mutate({ id: p.id, delta: -1 })} aria-label="-1"><Minus className="h-4 w-4" /></Button>
                                                <Button size="sm" variant="ghost" onClick={() => stock.mutate({ id: p.id, delta: 1 })} aria-label="+1"><Plus className="h-4 w-4" /></Button>
                                            </span>
                                        )}
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
        </div>
    );
}
