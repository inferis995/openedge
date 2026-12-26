import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { ChevronDown, Search } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput } from '@/components/ui/filters';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { modulesApi, type CatalogModule, type ModuleChange } from '@/api/modules';
import { orgModulesKey, useModuleCatalog } from '@/hooks/useOrgModules';
import { dependenciesOf, dependentsOf, localName } from '@/lib/modules';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * An organization's modules, from the server's catalog: the vertical packs,
 * with one switch per pack and one per module, and below them the core,
 * always on.
 *
 * Switching a module on switches on what it requires; switching off one that
 * others require asks first, then switches those off too: the server applies
 * the same rule (internal/modules.Resolve), so the page and the API agree.
 * Switching off keeps the module's data. Only a global administrator changes
 * anything; everyone else sees the state.
 */
export function OrgModulesField({ orgId }: { orgId: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { isGlobalAdmin } = useAuthStore();
    const canEdit = isGlobalAdmin();
    const [busy, setBusy] = useState(false);
    const [pending, setPending] = useState<{ keys: string[]; dependents: string[] } | null>(null);
    const [search, setSearch] = useState('');
    const { data: catalog, isError: catalogError, error: catalogErr, refetch: refetchCatalog } = useModuleCatalog();
    const { data: states, isError: statesError, error: statesErr, refetch: refetchStates } = useQuery({
        queryKey: orgModulesKey(orgId),
        queryFn: () => modulesApi.forOrg(orgId),
        retry: false,
    });

    if (catalogError || statesError) {
        return <ErrorState title={t('modulesPage.load_failed')} error={catalogErr ?? statesErr} onRetry={() => { void refetchCatalog(); void refetchStates(); }} />;
    }
    if (!catalog || !states) return <PageSkeleton rows={8} />;

    const lang = i18n.language;
    const enabled = new Set(states.filter((m) => m.enabled).map((m) => m.key));
    const byKey = new Map(catalog.modules.map((m) => [m.key, m]));
    const nameOf = (key: string) => localName(byKey.get(key)?.name, lang) || key;
    const names = (keys: string[]) => keys.map(nameOf).join(', ');

    const apply = async (change: ModuleChange) => {
        setBusy(true);
        try {
            const next = await modulesApi.change(orgId, change);
            qc.setQueryData(orgModulesKey(orgId), next);
            toast.success(t('modulesPage.saved'));
        } catch {
            toast.error(t('modulesPage.failed'));
        } finally {
            setBusy(false);
        }
    };

    const switchOn = (keys: string[]) => {
        const brought = [...new Set(keys.flatMap((k) => dependenciesOf(catalog, k)))]
            .filter((k) => !enabled.has(k) && !keys.includes(k));
        if (brought.length > 0) toast.info(t('modulesPage.enabled_with', { modules: names(brought) }));
        void apply({ enable: keys });
    };

    const switchOff = (keys: string[]) => {
        const dependents = [...new Set(keys.flatMap((k) => dependentsOf(catalog, k)))]
            .filter((k) => enabled.has(k) && !keys.includes(k));
        if (dependents.length > 0) {
            setPending({ keys, dependents });
            return;
        }
        void apply({ disable: keys });
    };

    const q = search.trim().toLowerCase();
    const matches = (m: CatalogModule) => !q
        || `${localName(m.name, lang)} ${localName(m.description, lang)} ${m.key}`.toLowerCase().includes(q);
    const packs = catalog.packs.filter((p) => !p.core)
        .map((pack) => ({ pack, mods: catalog.modules.filter((m) => m.pack === pack.key) }))
        .map((p) => ({ ...p, shown: p.mods.filter(matches) }))
        .filter((p) => p.shown.length > 0);
    const core = catalog.modules.filter((m) => m.core);
    const coreShown = core.filter(matches);

    return (
        <div className="space-y-6">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <SearchInput value={search} onValueChange={setSearch} placeholder={t('modulesPage.search')} />
                <p className="min-w-0 flex-1 basis-64 text-sm text-muted-foreground">
                    {canEdit ? t('modulesPage.keeps_data') : t('modulesPage.read_only')}
                </p>
            </div>

            {packs.map(({ pack, mods, shown }) => {
                const on = mods.filter((m) => enabled.has(m.key)).length;
                const name = localName(pack.name, lang);
                return (
                    <section key={pack.key} className="rounded-lg border bg-card" aria-labelledby={`pack-${pack.key}`}>
                        <header className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-4 gap-y-0.5 border-b bg-muted/40 px-4 py-3 sm:px-5">
                            <h2 id={`pack-${pack.key}`} className="text-base font-semibold">{name}</h2>
                            {/* On a phone the description takes the whole width, under the switch. */}
                            <p className="row-start-2 max-w-[80ch] text-sm text-muted-foreground max-sm:col-span-2">{localName(pack.description, lang)}</p>
                            <div className="flex items-center gap-3 self-start pt-0.5 sm:row-span-2">
                                <span className="text-right text-sm text-muted-foreground">{t('modulesPage.pack_count', { on, total: mods.length })}</span>
                                {canEdit && (
                                    <Switch checked={on === mods.length} disabled={busy} aria-label={t('modulesPage.pack_switch', { pack: name })}
                                        onCheckedChange={(v) => (v ? switchOn(mods.map((m) => m.key)) : switchOff(mods.map((m) => m.key)))} />
                                )}
                            </div>
                        </header>
                        <div className="divide-y">
                            {shown.map((m) => (
                                <ModuleRow key={m.key} module={m} lang={lang} checked={enabled.has(m.key)} busy={busy} canEdit={canEdit}
                                    requires={names(m.requires)} neededBy={names(catalog.modules.filter((x) => x.requires.includes(m.key)).map((x) => x.key))}
                                    onChange={(v) => (v ? switchOn([m.key]) : switchOff([m.key]))} />
                            ))}
                        </div>
                    </section>
                );
            })}

            {packs.length === 0 && coreShown.length === 0 && (
                <EmptyState icon={Search} title={t('modulesPage.no_match')} className="rounded-lg border bg-card"
                    action={<Button variant="outline" size="sm" onClick={() => setSearch('')}>{t('common.clear_search')}</Button>} />
            )}

            {/* The core cannot be switched: it is here to be read, not to be used. */}
            {coreShown.length > 0 && (
                <details className="group rounded-lg border bg-card" open={q ? true : undefined}>
                    <summary className="flex cursor-pointer list-none items-start justify-between gap-4 px-4 py-3 sm:px-5 [&::-webkit-details-marker]:hidden">
                        <span className="min-w-0 space-y-0.5">
                            <span className="block text-base font-semibold">{t('modulesPage.core_title')}</span>
                            <span className="block text-sm text-muted-foreground">{t('modulesPage.core_desc', { count: core.length })}</span>
                        </span>
                        <ChevronDown className="mt-1 size-4 shrink-0 text-muted-foreground transition-transform group-open:rotate-180" aria-hidden />
                    </summary>
                    <dl className="divide-y border-t">
                        {coreShown.map((m) => (
                            <div key={m.key} className="grid gap-x-6 px-4 py-2.5 text-sm sm:grid-cols-[13rem_minmax(0,1fr)] sm:px-5">
                                <dt className="font-medium">{localName(m.name, lang)}</dt>
                                <dd className="text-muted-foreground">{localName(m.description, lang)}</dd>
                            </div>
                        ))}
                    </dl>
                </details>
            )}

            <ConfirmDialog
                open={!!pending}
                title={t('modulesPage.confirm_title')}
                description={pending ? t('modulesPage.confirm_desc', {
                    modules: names(pending.keys), dependents: names(pending.dependents),
                }) : undefined}
                confirmLabel={t('modulesPage.confirm_ok')}
                cancelLabel={t('modulesPage.confirm_cancel')}
                destructive
                onConfirm={() => { if (pending) void apply({ disable: pending.keys }); }}
                onCancel={() => setPending(null)}
            />
        </div>
    );
}

function ModuleRow({ module: m, lang, checked, busy, canEdit, requires, neededBy, onChange }: {
    module: CatalogModule;
    lang: string;
    checked: boolean;
    busy: boolean;
    canEdit: boolean;
    requires: string;
    neededBy: string;
    onChange: (on: boolean) => void;
}) {
    const { t } = useTranslation();
    const id = `module-${m.key}`;
    return (
        <div className="flex items-start justify-between gap-4 px-4 py-3 sm:px-5">
            <div className="grid min-w-0 flex-1 gap-x-6 gap-y-0.5 text-sm sm:grid-cols-[13rem_minmax(0,1fr)]">
                <label htmlFor={canEdit ? id : undefined} className={cn('font-medium', canEdit && 'cursor-pointer')}>{localName(m.name, lang)}</label>
                <div className="min-w-0 space-y-0.5 text-muted-foreground">
                    <p>{localName(m.description, lang)}</p>
                    {(requires || neededBy) && (
                        <p className="text-xs">
                            {requires && <span className="mr-4">{t('modulesPage.requires', { modules: requires })}</span>}
                            {neededBy && <span>{t('modulesPage.needed_by', { modules: neededBy })}</span>}
                        </p>
                    )}
                </div>
            </div>
            {canEdit
                ? <Switch id={id} checked={checked} disabled={busy} onCheckedChange={onChange} className="shrink-0" />
                : <StatusBadge tone={checked ? 'good' : 'neutral'} className="mt-0.5 shrink-0">{checked ? t('settingsUx.on') : t('settingsUx.off')}</StatusBadge>}
        </div>
    );
}
