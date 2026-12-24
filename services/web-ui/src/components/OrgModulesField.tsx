import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Lock } from '@/components/icons';
import { Badge } from '@/components/ui/badge';
import { Switch } from '@/components/ui/switch';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { modulesApi, type CatalogModule, type ModuleChange } from '@/api/modules';
import { orgModulesKey, useModuleCatalog } from '@/hooks/useOrgModules';
import { dependenciesOf, dependentsOf, localName } from '@/lib/modules';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * An organization's modules, from the server's catalog: the core on top,
 * always on and locked; below it the vertical packs, with one switch per
 * pack and one per module.
 *
 * Switching a module on switches on what it requires; switching off one that
 * others require asks first, then switches those off too — the server applies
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
    const { data: catalog, isError: catalogError } = useModuleCatalog();
    const { data: states, isError: statesError } = useQuery({
        queryKey: orgModulesKey(orgId),
        queryFn: () => modulesApi.forOrg(orgId),
        retry: false,
    });

    if (catalogError || statesError) {
        return <p className="text-sm text-destructive">{t('modulesPage.load_failed')}</p>;
    }
    if (!catalog || !states) {
        return <p className="text-sm text-muted-foreground">{t('modulesPage.loading')}</p>;
    }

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

    const corePacks = catalog.packs.filter((p) => p.core);
    const verticalPacks = catalog.packs.filter((p) => !p.core);
    const core = catalog.modules.filter((m) => m.core);

    return (
        <div className="space-y-6">
            {/* The core: always on */}
            <section className="space-y-3">
                <div className="flex items-center gap-2">
                    <Lock className="size-4 text-muted-foreground" />
                    <h3 className="text-sm font-semibold">
                        {corePacks.map((p) => localName(p.name, lang)).join(', ') || t('modulesPage.core')}
                    </h3>
                    <Badge variant="outline">{t('modulesPage.always_on')}</Badge>
                </div>
                <p className="text-sm text-muted-foreground">{t('modulesPage.core_desc')}</p>
                <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
                    {core.map((m) => (
                        <div key={m.key} className="flex min-w-0 items-start gap-2.5 rounded-md border bg-muted/30 px-3 py-2">
                            <Lock className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-label={t('modulesPage.locked')} />
                            <div className="min-w-0">
                                <p className="truncate text-sm font-medium">{localName(m.name, lang)}</p>
                                <p className="line-clamp-2 text-xs text-muted-foreground">{localName(m.description, lang)}</p>
                            </div>
                        </div>
                    ))}
                </div>
            </section>

            {/* The vertical packs */}
            {verticalPacks.map((pack) => {
                const mods = catalog.modules.filter((m) => m.pack === pack.key);
                if (mods.length === 0) return null;
                const on = mods.filter((m) => enabled.has(m.key)).length;
                const all = on === mods.length;
                return (
                    <section key={pack.key} className="space-y-3 rounded-lg border p-3 sm:p-4">
                        <div className="flex items-start justify-between gap-3">
                            <div className="min-w-0">
                                <h3 className="text-sm font-semibold">{localName(pack.name, lang)}</h3>
                                <p className="text-sm text-muted-foreground">{localName(pack.description, lang)}</p>
                            </div>
                            <div className="flex shrink-0 items-center gap-2">
                                <span className="text-xs text-muted-foreground">
                                    {t('modulesPage.pack_count', { on, total: mods.length })}
                                </span>
                                <Switch
                                    checked={all}
                                    disabled={!canEdit || busy}
                                    aria-label={t('modulesPage.pack_switch', { pack: localName(pack.name, lang) })}
                                    onCheckedChange={(v) => (v
                                        ? switchOn(mods.map((m) => m.key))
                                        : switchOff(mods.map((m) => m.key)))}
                                />
                            </div>
                        </div>
                        <div className="divide-y rounded-md border">
                            {mods.map((m) => (
                                <ModuleRow key={m.key} module={m} lang={lang}
                                    checked={enabled.has(m.key)} disabled={!canEdit || busy}
                                    requires={names(m.requires)}
                                    onChange={(v) => (v ? switchOn([m.key]) : switchOff([m.key]))} />
                            ))}
                        </div>
                    </section>
                );
            })}

            <p className="text-xs text-muted-foreground">
                {canEdit ? t('modulesPage.keeps_data') : t('modulesPage.read_only')}
            </p>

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

function ModuleRow({ module: m, lang, checked, disabled, requires, onChange }: {
    module: CatalogModule;
    lang: string;
    checked: boolean;
    disabled: boolean;
    requires: string;
    onChange: (on: boolean) => void;
}) {
    const { t } = useTranslation();
    const id = `module-${m.key}`;
    return (
        <div className="flex items-start justify-between gap-3 px-3 py-2.5">
            <label htmlFor={id} className="min-w-0 cursor-pointer">
                <span className="block text-sm font-medium">{localName(m.name, lang)}</span>
                <span className="block text-xs text-muted-foreground">{localName(m.description, lang)}</span>
                {requires && (
                    <span className="block text-xs text-muted-foreground">{t('modulesPage.requires', { modules: requires })}</span>
                )}
            </label>
            <Switch id={id} checked={checked} disabled={disabled} onCheckedChange={onChange} />
        </div>
    );
}
