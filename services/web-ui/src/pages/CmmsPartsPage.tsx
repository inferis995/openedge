import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { cmmsApi, type SparePart } from '@/api/buildings';
import { Minus, Package, Plus } from '@/components/icons';
import { FieldGroup } from '@/components/mes/common';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { apiError, money, num } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Spare parts and their stock: what to reorder first, then the rest.

export default function CmmsPartsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [creating, setCreating] = useState(false);
    const [search, setSearch] = useState('');
    const [onlyLow, setOnlyLow] = useState(false);
    const parts = useQuery({ queryKey: ['cmms-parts', selectedOrgId], queryFn: cmmsApi.parts, enabled: !!selectedOrgId });
    const all = parts.data;
    const rows = useMemo(() => {
        const q = search.trim().toLowerCase();
        return (all ?? []).filter((p) => (!onlyLow || p.low) && (!q || [p.code, p.name, p.location].some((v) => v?.toLowerCase().includes(q))))
            .sort((a, b) => Number(b.low) - Number(a.low)); // the order by code stays inside each half
    }, [all, search, onlyLow]);
    const page = usePagination(rows, 25);
    const stock = useMutation({
        mutationFn: (x: { id: number; delta: number }) => cmmsApi.adjustStock(x.id, x.delta),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['cmms-parts'] }),
        onError: (e) => toast.error(apiError(e)),
    });
    const header = {
        title: t('bld.cmms.parts_title'),
        description: t('vx.cmms.parts_help'),
        breadcrumbs: [{ label: t('bld.cmms.title'), to: '/cmms' }, { label: t('bld.cmms.parts') }],
    };
    if (!selectedOrgId) {
        return (
            <div className="space-y-4">
                <PageHeader {...header} />
                <p className="text-sm text-muted-foreground">{t('bld.pick_org')}</p>
            </div>
        );
    }
    const lang = i18n.language;
    const low = (all ?? []).filter((p) => p.low).length;
    const value = (p: SparePart) => Math.max(0, p.stock) * p.unit_cost;
    const located = (all ?? []).some((p) => p.location);
    return (
        <div className="space-y-4">
            <PageHeader {...header} actions={isAdmin && <Button onClick={() => setCreating(true)}><Plus className="size-4" aria-hidden />{t('vx.cmms.add_part')}</Button>} />
            <QueryState isLoading={parts.isLoading} error={all ? null : parts.error} onRetry={() => void parts.refetch()} errorTitle={t('vx.cmms.parts_failed')}>
                {all?.length === 0 ? (
                    <div className="rounded-lg border bg-card">
                        <EmptyState icon={Package} title={t('vx.cmms.no_parts')} description={t('vx.cmms.no_parts_hint')}
                            action={isAdmin && <Button variant="outline" onClick={() => setCreating(true)}>{t('vx.cmms.add_part')}</Button>} />
                    </div>
                ) : (
                    <>
                        <KpiGrid className="max-sm:*:last:col-span-2 xl:grid-cols-3">
                            <KpiTile label={t('bld.cmms.reorder')} value={low} tone={low > 0 ? 'warning' : undefined} />
                            <KpiTile label={t('vx.cmms.parts_count')} value={all?.length ?? '—'} />
                            <KpiTile label={t('vx.cmms.stock_value')} value={money((all ?? []).reduce((s, p) => s + value(p), 0), lang)} />
                        </KpiGrid>
                        <Toolbar>
                            <SearchInput value={search} onValueChange={setSearch} placeholder={t('vx.cmms.part_search')} className="sm:w-72" />
                            <FilterChip pressed={onlyLow} onPressedChange={setOnlyLow} count={low}>{t('bld.cmms.reorder')}</FilterChip>
                        </Toolbar>
                        {rows.length === 0 ? (
                            <div className="rounded-lg border bg-card"><EmptyState icon={Package} title={t(onlyLow && !search ? 'vx.cmms.no_low' : 'vx.cmms.no_part_match')} /></div>
                        ) : (
                            <>
                                <ul className="divide-y overflow-hidden rounded-lg border bg-card sm:hidden">
                                    {page.visible.map((p) => (
                                        <li key={p.id} className="space-y-2 px-4 py-3">
                                            <div className="flex items-start justify-between gap-4">
                                                <div className="min-w-0">
                                                    <p className="text-base font-medium leading-snug">{p.name}</p>
                                                    <p className="text-xs text-muted-foreground"><span className="font-mono">{p.code}</span>{p.location && <span className="ml-2">{p.location}</span>}</p>
                                                </div>
                                                <p className="whitespace-nowrap text-lg leading-snug"><Stock p={p} /></p>
                                            </div>
                                            <div className="flex items-center justify-between gap-4">
                                                <p className="text-sm text-muted-foreground">
                                                    <span className="block">{t('vx.cmms.min_is', { n: num(p.min_stock, lang, 2), unit: p.unit })}</span>
                                                    <span className="block">{t('vx.cmms.cost_each', { cost: money(p.unit_cost, lang), value: money(value(p), lang) })}</span>
                                                </p>
                                                {isAdmin && <Stepper p={p} onStep={(delta) => stock.mutate({ id: p.id, delta })} />}
                                            </div>
                                        </li>
                                    ))}
                                </ul>
                                <div className="overflow-x-auto rounded-lg border bg-card max-sm:hidden">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead>{t('bld.cmms.part')}</TableHead>
                                                {located && <TableHead>{t('vx.cmms.asset_location')}</TableHead>}
                                                <TableHead className="text-right">{t('bld.cmms.stock')}</TableHead>
                                                <TableHead className="text-right">{t('bld.cmms.min_stock')}</TableHead>
                                                <TableHead className="text-right">{t('bld.cmms.unit_cost')}</TableHead>
                                                <TableHead className="text-right">{t('vx.cmms.value')}</TableHead>
                                                {isAdmin && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {page.visible.map((p) => (
                                                <TableRow key={p.id}>
                                                    <TableCell>
                                                        <span className="flex flex-wrap items-center gap-x-3 gap-y-1 font-medium">{p.name}{p.low && <StatusBadge tone="warning">{t('bld.cmms.reorder')}</StatusBadge>}</span>
                                                        <span className="font-mono text-xs text-muted-foreground">{p.code}</span>
                                                    </TableCell>
                                                    {located && <TableCell>{p.location || <span className="text-muted-foreground">—</span>}</TableCell>}
                                                    <TableCell className="text-right"><Stock p={p} /></TableCell>
                                                    <TableCell className="text-right">{num(p.min_stock, lang, 2)} <span className="text-muted-foreground">{p.unit}</span></TableCell>
                                                    <TableCell className="text-right">{money(p.unit_cost, lang)}</TableCell>
                                                    <TableCell className="text-right">{money(value(p), lang)}</TableCell>
                                                    {isAdmin && <TableCell><Stepper p={p} onStep={(delta) => stock.mutate({ id: p.id, delta })} /></TableCell>}
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </div>
                            </>
                        )}
                        <DataTablePagination {...page} />
                    </>
                )}
            </QueryState>
            {creating && <PartCreateDialog onClose={() => setCreating(false)} />}
        </div>
    );
}

function Stock({ p }: { p: SparePart }) {
    const { i18n } = useTranslation();
    return <><span className={p.low ? 'font-semibold text-status-warning' : 'font-semibold'}>{num(p.stock, i18n.language, 2)}</span> <span className="text-sm text-muted-foreground">{p.unit}</span></>;
}

/** One taken from the shelf, one put back. */
function Stepper({ p, onStep }: { p: SparePart; onStep: (delta: number) => void }) {
    const { t } = useTranslation();
    return (
        <span className="flex shrink-0 justify-end gap-1 max-sm:gap-2">
            <IconButton icon={Minus} label={t('vx.cmms.stock_minus', { name: p.name })} variant="outline" size="sm" className="max-sm:size-11" onClick={() => onStep(-1)} />
            <IconButton icon={Plus} label={t('vx.cmms.stock_plus', { name: p.name })} variant="outline" size="sm" className="max-sm:size-11" onClick={() => onStep(1)} />
        </span>
    );
}

function PartCreateDialog({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [form, setForm] = useState({ code: '', name: '', unit: 'pz', stock: '0', min_stock: '0', unit_cost: '0' });
    const [tried, setTried] = useState(false);
    const add = useMutation({
        mutationFn: () => cmmsApi.savePart({ code: form.code, name: form.name, unit: form.unit, stock: Number(form.stock),
            min_stock: Number(form.min_stock), unit_cost: Number(form.unit_cost) }),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['cmms-parts'] });
            toast.success(t('vx.cmms.part_added'));
            onClose();
        },
        onError: (e) => toast.error(apiError(e)),
    });
    const bind = (k: keyof typeof form) => ({ id: `part-${k}`, value: form[k], onChange: (e: { target: { value: string } }) => setForm({ ...form, [k]: e.target.value }) });
    const number = { type: 'number', inputMode: 'decimal', min: '0', step: 'any', className: 'text-right' } as const;
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t('vx.cmms.add_part')}</DialogTitle></DialogHeader>
                <div className="space-y-5">
                    <div className="grid gap-4 sm:grid-cols-[10rem_minmax(0,1fr)]">
                        <Field label={t('bld.cmms.code')} htmlFor="part-code" error={tried && !form.code && t('vx.cmms.code_missing')}>
                            <Input {...bind('code')} autoComplete="off" aria-invalid={tried && !form.code} />
                        </Field>
                        <Field label={t('bld.name')} htmlFor="part-name" error={tried && !form.name && t('vx.cmms.name_missing')}>
                            <Input {...bind('name')} aria-invalid={tried && !form.name} />
                        </Field>
                    </div>
                    <div className="border-t pt-4">
                        <FieldGroup title={t('vx.cmms.group_stock')} className="grid-cols-2">
                            <Field label={t('bld.cmms.unit')} htmlFor="part-unit"><Input {...bind('unit')} /></Field>
                            <Field label={t('bld.cmms.unit_cost')} htmlFor="part-unit_cost">
                                <div className="flex items-center gap-2"><Input {...bind('unit_cost')} {...number} /><span className="text-sm text-muted-foreground">€</span></div>
                            </Field>
                            <Field label={t('bld.cmms.stock')} htmlFor="part-stock"><Input {...bind('stock')} {...number} /></Field>
                            <Field label={t('bld.cmms.min_stock')} htmlFor="part-min_stock" hint={t('vx.cmms.min_stock_hint')}><Input {...bind('min_stock')} {...number} /></Field>
                        </FieldGroup>
                    </div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={() => { setTried(true); if (form.code && form.name) add.mutate(); }} disabled={add.isPending}>{t('vx.cmms.add_part_submit')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
