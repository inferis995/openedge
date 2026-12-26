import { useMemo, useState, type CSSProperties } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Gauge, Plus } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { PageHeader } from '@/components/ui/page-header';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { DataTableToolbar } from '@/components/ui/data-table';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';
import { RowActions } from '@/components/table/RowActions';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { tagsApi } from '@/api/tags';
import { energyApi, flattenTree, type CarrierKey, type Meter } from '@/api/energy';
import { CARRIERS, Qty } from '@/components/energy/common';
import { MeterDialog } from '@/components/energy/MeterDialog';
import { MeterProfile } from '@/components/energy/MeterProfile';
import { apiError } from '@/lib/energyFormat';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';

const empty = (): Partial<Meter> => ({
    name: '', code: '', kind: 'general', carrier: 'electricity', mode: 'counter', multiplier: 1, parent_id: null, area_id: null,
    tag_id: null, power_tag_id: null, cost_center: '', contracted_kw: null, peak_threshold_kw: null, enabled: true, notes: '',
});

export default function EnergyMetersPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const { user } = useAuthStore();
    const isAdmin = user?.role === 'admin';
    const { data: meters = [], isLoading, error, refetch } = useQuery({ queryKey: ['energy-meters'], queryFn: energyApi.meters });
    const [search, setSearch] = useState('');
    const [carrier, setCarrier] = useState<CarrierKey | ''>('');
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const { data: areas = [] } = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll() });
    const { data: tags = [] } = useQuery({ queryKey: ['tags-all'], queryFn: () => tagsApi.getAllTags() });
    const [edit, setEdit] = useState<Partial<Meter> | null>(null);
    const [profile, setProfile] = useState<Meter | null>(null);
    const flat = useMemo(() => {
        const q = search.trim().toLowerCase();
        return flattenTree(meters).filter(({ item: m }) => (!carrier || m.carrier === carrier)
            && (!q || [m.name, m.code, m.cost_center].some((v) => v?.toLowerCase().includes(q))));
    }, [meters, search, carrier]);
    const present = CARRIERS.filter((c) => meters.some((m) => m.carrier === c));
    const manySites = new Set(meters.map((m) => m.site_id)).size > 1;
    const tagName = (id: number) => {
        const x = tags.find((y) => y.id === id);
        return x ? x.alias || x.code : `#${id}`;
    };
    const siteName = (id: number) => sites.find((s) => s.id === id)?.name ?? `#${id}`;

    const save = useMutation({
        mutationFn: (m: Partial<Meter>) => energyApi.saveMeter(m),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['energy-meters'] });
            setEdit(null);
            toast.success(t('common.saved'));
        },
        onError: (e) => toast.error(apiError(e)),
    });
    const remove = async (m: Meter) => {
        if (!(await confirmAction({ title: t('energy.meters.delete_confirm', { name: m.name }), destructive: true }))) return;
        try {
            await energyApi.deleteMeter(m.id);
            void qc.invalidateQueries({ queryKey: ['energy-meters'] });
        } catch (e) {
            const status = (e as { response?: { status?: number } })?.response?.status;
            toast.error(status === 409 ? t('energy.meters.in_use') : apiError(e));
        }
    };
    const add = () => setEdit({ ...empty(), site_id: sites[0]?.id });

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('energy.meters.title')}
                description={t('energy.meters.subtitle')}
                breadcrumbs={[{ label: t('energy.title'), to: '/energy' }, { label: t('energy.meters.title') }]}
                actions={isAdmin && meters.length > 0 && <Button onClick={add}><Plus size={16} /> {t('energy.meters.add')}</Button>}
            />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.meters.load_failed')}>
                {meters.length === 0 ? (
                    <Card>
                        <EmptyState icon={Gauge} title={t('vx.energy.no_meters')} description={t('vx.energy.no_meters_hint')}
                            action={isAdmin ? <Button onClick={add}>{t('vx.energy.create_tree')}</Button> : undefined} />
                    </Card>
                ) : (
                    <>
                        <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('vx.meters.search')} filters={present.length > 1 && (
                            <NativeSelect aria-label={t('energy.carrier')} className="max-sm:w-full" value={carrier} onChange={(e) => setCarrier(e.target.value as CarrierKey | '')}>
                                <option value="">{t('energy.all_carriers')}</option>
                                {present.map((c) => <option key={c} value={c}>{t(`energy.carriers.${c}`)}</option>)}
                            </NativeSelect>
                        )} />
                        <div className="overflow-x-auto rounded-lg border bg-card">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('energy.meter')}</TableHead>
                                        <TableHead>{t('energy.carrier')}</TableHead>
                                        {manySites && <TableHead>{t('energy.site')}</TableHead>}
                                        <TableHead>{t('energy.meters.tag')}</TableHead>
                                        <TableHead>{t('energy.cost_center')}</TableHead>
                                        <TableHead className="text-right">{t('energy.peak_threshold')}</TableHead>
                                        <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {flat.length === 0 && (
                                        <TableRow className="hover:bg-transparent">
                                            <TableCell colSpan={manySites ? 7 : 6} className="h-20 text-center text-muted-foreground">{t('empty.no_match')}</TableCell>
                                        </TableRow>
                                    )}
                                    {flat.map(({ item: m, depth }) => {
                                        const parent = m.parent_id ? meters.find((x) => x.id === m.parent_id) : undefined;
                                        const kw = m.peak_threshold_kw ?? m.contracted_kw;
                                        return (
                                            <TableRow key={m.id} className={cn(!m.enabled && 'text-muted-foreground')}>
                                                <TableCell style={{ '--indent': `${16 + depth * 22}px` } as CSSProperties} className="sm:pl-(--indent)!">
                                                    <div>
                                                        <span className={cn(depth === 0 ? 'font-semibold' : 'font-medium')}>{m.name}</span>
                                                        {!m.enabled && <StatusBadge tone="neutral" className="ml-2">{t('energy.meters.off')}</StatusBadge>}
                                                        {m.code && <span className="block text-xs text-muted-foreground">{m.code}</span>}
                                                    </div>
                                                </TableCell>
                                                <TableCell>
                                                    <div>{t(`energy.carriers.${m.carrier}`)}
                                                        <span className={cn('block text-xs text-muted-foreground', parent && 'max-sm:hidden')}>{t(`energy.meters.kinds.${m.kind}`)}</span>
                                                        {/* As a card the row loses its place in the tree: said in words. */}
                                                        {parent && <span className="block text-xs text-muted-foreground sm:hidden">{t('energy.meters.under', { name: parent.name })}</span>}
                                                    </div>
                                                </TableCell>
                                                {manySites && <TableCell>{siteName(m.site_id)}</TableCell>}
                                                <TableCell>
                                                    {m.tag_id
                                                        ? <div>{tagName(m.tag_id)}<span className="block text-xs text-muted-foreground">{t(`energy.meters.modes.${m.mode}`)}</span></div>
                                                        : <span className="text-status-warning">{t('energy.meters.no_tag')}</span>}
                                                </TableCell>
                                                <TableCell className={cn(!m.cost_center && 'max-sm:hidden!')}>{m.cost_center || <span className="text-muted-foreground">–</span>}</TableCell>
                                                <TableCell className={cn('text-right', kw == null && 'max-sm:hidden!')}><Qty value={kw} unit="kW" decimals={0} lang={lang} /></TableCell>
                                                <TableCell>
                                                    <RowActions label={m.name} actions={[
                                                        { id: 'profile', label: t('energy.meters.profile'), primary: true, onSelect: () => setProfile(m) },
                                                        ...(isAdmin ? [
                                                            { id: 'edit', label: t('common.edit'), onSelect: () => setEdit({ ...m }) },
                                                            { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void remove(m) },
                                                        ] : []),
                                                    ]} />
                                                </TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        </div>
                    </>
                )}
            </QueryState>

            {edit && <MeterDialog initial={edit} meters={meters} sites={sites} areas={areas} tags={tags} saving={save.isPending} onSave={(m) => save.mutate(m)} onClose={() => setEdit(null)} />}
            {profile && <MeterProfile meter={profile} onClose={() => setProfile(null)} />}
        </div>
    );
}
