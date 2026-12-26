import { useMemo, useRef, useState } from 'react';
import { useIsFetching, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { RefreshCw } from '@/components/icons';
import { AlarmsPane } from '@/components/i3x/AlarmsPane';
import { EquipmentTree } from '@/components/i3x/EquipmentTree';
import { buildTree, formatAt, type TreeNode } from '@/components/i3x/format';
import { ObjectPane } from '@/components/i3x/ObjectPane';
import { alarmsQuery, equipmentQuery, openAlarms } from '@/components/i3x/queries';
import { Reference } from '@/components/i3x/Reference';
import { CopyField } from '@/components/settings/CopyField';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SettingsField } from '@/components/settings/SettingsForm';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useAuthStore } from '@/stores/useAuthStore';

/** Above this many nodes the tree opens on its roots only. */
const OPEN_ALL = 60;

/** The explorer of the i3X API: the tree, the object, its values, the call and its answer. */
export default function I3XPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const writeAllowed = useAuthStore().canI3xWrite();
    const equipment = useQuery(equipmentQuery);
    const alarms = useQuery(alarmsQuery);
    const fetching = useIsFetching({ queryKey: ['i3x'] }) > 0;
    // Null until the user opens or closes a node: the tree opens as its size suggests.
    const [opened, setOpened] = useState<Set<string> | null>(null);
    const [selectedId, setSelectedId] = useState<string | null>(null);
    const pane = useRef<HTMLDivElement>(null);

    const items = useMemo(() => equipment.data?.items ?? [], [equipment.data]);
    const { roots, byId } = useMemo(() => {
        const tree = buildTree(items);
        const index = new Map<string, TreeNode>();
        const walk = (nodes: TreeNode[]) => nodes.forEach((n) => { index.set(n.id, n); walk(n.children); });
        walk(tree);
        return { roots: tree, byId: index };
    }, [items]);
    const expanded = opened ?? new Set((items.length <= OPEN_ALL ? items : roots).map((n) => n.id));
    // Without a choice, the first object with values.
    const selected = (selectedId ? byId.get(selectedId) : undefined) ?? byId.get(items.find((e) => e.type === 'Equipment')?.id ?? '') ?? roots[0];
    const gateways = items.filter((e) => e.type === 'Equipment').length;
    const open = openAlarms(alarms.data?.items ?? []).length;

    const toggle = (id: string) => {
        const next = new Set(expanded);
        if (next.has(id)) next.delete(id); else next.add(id);
        setOpened(next);
    };
    const select = (n: TreeNode) => {
        setSelectedId(n.id);
        // Under the tree on a phone: bring the object into view.
        if (window.innerWidth < 1024) pane.current?.scrollIntoView({ block: 'start' });
        if (n.children.length || n.parentId) setOpened(new Set([...expanded, n.id, ...(n.parentId ? [n.parentId] : [])]));
    };

    return (
        <div className="space-y-6">
            <SettingsPageHeader title="i3X Access API" description={t('settingsUx.i3x.explorer_desc')} actions={(
                <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
                    {equipment.dataUpdatedAt > 0 && <span>{t('i3xPage.updated_at', { time: formatAt(new Date(equipment.dataUpdatedAt).toISOString()) })}</span>}
                    <Button variant="outline" size="sm" disabled={fetching} onClick={() => void qc.invalidateQueries({ queryKey: ['i3x'] })}>
                        <RefreshCw className="size-4" aria-hidden /> {t('i3xPage.refresh')}
                    </Button>
                </div>
            )} />
            <Tabs defaultValue="browser">
                <TabsList>
                    <TabsTrigger value="browser">{t('i3xPage.tab_browser')}</TabsTrigger>
                    <TabsTrigger value="alarms">{alarms.data ? t('i3xPage.tab_alarms_count', { count: open }) : t('i3xPage.tab_alarms')}</TabsTrigger>
                </TabsList>
                <TabsContent value="browser" className="pt-4">
                    <QueryState isLoading={equipment.isLoading} error={equipment.data ? undefined : equipment.error} onRetry={() => void equipment.refetch()}>
                        {items.length === 0 || !selected ? (
                            <p className="rounded-lg border bg-card p-6 text-center text-sm text-muted-foreground">{t('i3xPage.no_equipment')}</p>
                        ) : (
                            <div className="grid overflow-hidden rounded-lg border bg-card xl:grid-cols-[14rem_minmax(0,1fr)] 2xl:grid-cols-[18rem_minmax(0,1fr)]">
                                <nav aria-label={t('i3xPage.hierarchy')} className="max-xl:border-b xl:border-r">
                                    <div className="px-4 pb-2 pt-4">
                                        <h2 className="text-sm font-semibold">{t('i3xPage.hierarchy')}</h2>
                                        <p className="text-xs text-muted-foreground">{t('i3xPage.tree_counts', { gateways, nodes: items.length - gateways })}</p>
                                    </div>
                                    <div className="overflow-y-auto px-2 pb-3 max-xl:max-h-72">
                                        <EquipmentTree nodes={roots} selected={selected.id} expanded={expanded} onSelect={select} onToggle={toggle} />
                                    </div>
                                </nav>
                                <div ref={pane} className="min-w-0 scroll-mt-2"><ObjectPane node={selected} writeAllowed={writeAllowed} onSelect={select} /></div>
                            </div>
                        )}
                    </QueryState>
                </TabsContent>
                <TabsContent value="alarms" className="pt-4"><AlarmsPane writeAllowed={writeAllowed} /></TabsContent>
            </Tabs>
        </div>
    );
}

const link = 'text-sm text-primary underline underline-offset-4';

/**
 * The i3X integration as a setting: whether it is on, how a client
 * authenticates and with which rights, where the reference is. Browsing and
 * writing by hand is a developer tool (Sistema › Strumenti sviluppatore).
 */
export function I3XSettingsPage() {
    const { t } = useTranslation();
    const admin = useAuthStore().isAdmin();
    return (
        <div className="space-y-6">
            <SettingsPageHeader title="i3X" description={t('settingsUx.i3x.config_desc')} secondaryActions={admin ? (
                <Button variant="outline" size="sm" asChild><Link to="/settings/system/developer">{t('settingsUx.i3x.open_explorer')}</Link></Button>
            ) : undefined} />
            <SettingsCard title={t('settingsUx.i3x.access_title')} description={t('settingsUx.i3x.access_desc')}
                actions={<StatusBadge tone="good">{t('settingsUx.i3x.enabled')}</StatusBadge>}>
                <div className="divide-y">
                    <SettingsField id="i3x-base" label={t('settingsUx.i3x.base_url')} help={t('settingsUx.i3x.base_url_help')}>
                        <CopyField id="i3x-base" value={`${window.location.origin}/api/i3x/v1`} label={t('settingsUx.i3x.base_url')} />
                    </SettingsField>
                    <SettingsField label={t('settingsUx.i3x.credentials')} help={t('settingsUx.i3x.credentials_help')}>
                        <div className="space-y-1 font-mono text-sm">
                            <p className="break-all">Authorization: Bearer &lt;token&gt;</p>
                            <p className="break-all">X-Organization-ID: &lt;n&gt;</p>
                        </div>
                        {admin && <p className="mt-2"><Link to="/settings/security/api-keys" className={link}>{t('settingsUx.i3x.manage_keys')}</Link></p>}
                    </SettingsField>
                    <SettingsField label={t('settingsUx.i3x.write')} help={t('settingsUx.i3x.write_help')}>
                        {admin ? <Link to="/settings/users" className={link}>{t('settingsUx.i3x.manage_users')}</Link>
                            : <span className="text-sm text-muted-foreground">{t('settingsUx.i3x.ask_admin')}</span>}
                    </SettingsField>
                    <SettingsField label={t('settingsUx.i3x.docs')} help={t('settingsUx.i3x.docs_help')}>
                        <div className="flex flex-col items-start gap-1">
                            <a href="/swagger/index.html" target="_blank" rel="noreferrer" className={link}>{t('settingsUx.i3x.docs_api')}</a>
                            <a href="https://www.cesmii.org/" target="_blank" rel="noreferrer" className={link}>{t('settingsUx.i3x.docs_cesmii')}</a>
                        </div>
                    </SettingsField>
                </div>
            </SettingsCard>
            <Reference />
        </div>
    );
}
