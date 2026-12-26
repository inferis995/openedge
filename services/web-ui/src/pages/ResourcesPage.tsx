import { useMemo, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { DoorOpen, Plus } from '@/components/icons';

import { resourcesApi, type Resource } from '@/api/resources';
import { PickOrg } from '@/components/buildings/common';
import { ResourceCard } from '@/components/resources/ResourceCard';
import { ResourceDialog } from '@/components/resources/ResourceDialog';
import { ServicesSection } from '@/components/resources/ServicesSection';
import { SettingsDialog } from '@/components/resources/SettingsDialog';
import { useActions, useBookingsNow, useReread, useResources, useResourceSettings } from '@/components/resources/useResources';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, QueryState } from '@/components/ui/page-state';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { useNow } from '@/hooks/useNow';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { isForced, lastActions, runState } from '@/lib/resources';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Booked resources (docs/modules/RESOURCES.md): what runs now and should,
// why, what comes next; the override by hand; for the administrators the
// resources themselves, their services and the settings.

const NOTHING = new Map();

export default function ResourcesPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const reread = useReread();
    const now = useNow(10_000);
    const list = useResources(10_000);
    const actions = useActions(10_000);
    const bookings = useBookingsNow(30_000);
    const settings = useResourceSettings();
    const [search, setSearch] = useState('');
    const [editing, setEditing] = useState<Resource | 'new' | null>(null);
    const [configuring, setConfiguring] = useState(false);
    // The plan that is open: the first resource's until another one is asked for.
    const [open, setOpen] = useState<number | null>();
    const remove = useMutation({
        mutationFn: (id: number) => resourcesApi.remove(id),
        onSuccess: () => { reread(); showApiSuccess(t('res.deleted')); },
        onError: (e) => showApiError(e),
    });
    const last = useMemo(() => lastActions(actions.data ?? []), [actions.data]);
    const rows = useMemo(() => {
        const q = search.trim().toLowerCase();
        return (list.data ?? []).filter((r) => !q || [r.code, r.name, r.kind].some((v) => v.toLowerCase().includes(q)));
    }, [list.data, search]);
    const page = usePagination(rows, 20);
    if (!selectedOrgId) return <PickOrg title={t('res.title')} />;

    const all = list.data ?? [];
    const failed = all.filter((r) => runState(r, last.get(r.id)) === 'failed').length;
    const forced = all.filter((r) => isForced(r, now)).length;
    const shown = open === undefined ? page.visible[0]?.id : open;
    const askRemove = async (r: Resource) => {
        if (await confirmAction({ title: t('res.delete_title', { code: r.code }), description: t('res.delete_help'), destructive: true })) remove.mutate(r.id);
    };
    const add = <Button onClick={() => setEditing('new')}><Plus size={16} aria-hidden />{t(all.length ? 'res.new' : 'res.empty.create')}</Button>;
    return (
        <div className="space-y-6">
            <PageHeader title={t('res.title')} description={t('res.help')}
                secondaryActions={isAdmin && settings.data && <Button variant="outline" onClick={() => setConfiguring(true)}>{t('res.settings')}</Button>}
                actions={isAdmin && all.length > 0 && add} />
            {all.length > 0 && actions.error && <ErrorState className="py-4" title={t('res.actions_failed')} error={actions.error} onRetry={() => void actions.refetch()} />}
            {isAdmin && settings.error && <ErrorState className="py-4" title={t('res.settings_failed')} error={settings.error} onRetry={() => void settings.refetch()} />}
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} errorTitle={t('res.load_failed')} skeleton="cards">
                {all.length === 0 ? (
                    <Card><EmptyState icon={DoorOpen} title={t('res.empty.title')} description={t('res.empty.help')}
                        action={isAdmin ? add : <p className="text-sm text-muted-foreground">{t('res.empty.ask')}</p>} /></Card>
                ) : (
                    <div className="space-y-4">
                        <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                            <KpiTile label={t('res.kpi.count')} value={all.length} />
                            <KpiTile label={t('res.kpi.on')} value={all.filter((r) => r.state === 'on').length} />
                            <KpiTile label={t('res.kpi.forced')} value={forced} tone={forced ? 'warning' : undefined} help={t('res.kpi.forced_help')} />
                            <KpiTile label={t('res.kpi.failed')} value={actions.data && !actions.error ? failed : '–'} tone={failed ? 'critical' : undefined} help={t('res.kpi.failed_help')} />
                        </KpiGrid>
                        <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('res.search')} />
                        {rows.length === 0 && <Card className="px-4 py-8 text-center text-sm text-muted-foreground">{t('res.no_match')}</Card>}
                        <div className="space-y-3">
                            {page.visible.map((r) => (
                                <ResourceCard key={r.id} r={r} last={last.get(r.id)} bookings={bookings.data ?? NOTHING} now={now}
                                    open={shown === r.id} onToggle={() => setOpen(shown === r.id ? null : r.id)}
                                    onEdit={isAdmin ? () => setEditing(r) : undefined} onDelete={isAdmin ? () => void askRemove(r) : undefined} />
                            ))}
                        </div>
                        <DataTablePagination {...page} />
                    </div>
                )}
                {isAdmin && <div className="mt-6"><ServicesSection resources={all} /></div>}
            </QueryState>
            {editing && <ResourceDialog resource={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
            {configuring && settings.data && <SettingsDialog settings={settings.data} onClose={() => setConfiguring(false)} />}
        </div>
    );
}
