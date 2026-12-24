import { useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { TariffsTab } from '@/components/energy/settings/TariffsTab';
import { FactorsTab } from '@/components/energy/settings/FactorsTab';
import { VariablesTab } from '@/components/energy/settings/VariablesTab';
import { EnpiTab } from '@/components/energy/settings/EnpiTab';
import { GeneralTab } from '@/components/energy/settings/GeneralTab';
import { useAuthStore } from '@/stores/useAuthStore';

const TABS = ['tariffs', 'factors', 'variables', 'enpi', 'general'] as const;

export default function EnergySettingsPage() {
    const { t } = useTranslation();
    const { user } = useAuthStore();
    const admin = user?.role === 'admin';
    // ?tab= is how the energy pages open the right one.
    const [params, setParams] = useSearchParams();
    const tab = TABS.find((k) => k === params.get('tab')) ?? 'tariffs';
    // On a phone the strip is wider than the screen: a link to the last tab shows it.
    const strip = useRef<HTMLDivElement>(null);
    useEffect(() => { strip.current?.querySelector('[data-state=active]')?.scrollIntoView?.({ block: 'nearest', inline: 'center' }); }, [tab]);
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('energy.settings.title')} description={t('energy.settings.subtitle')} />
            <Tabs value={tab} onValueChange={(v) => setParams({ tab: v }, { replace: true })}>
                <TabsList ref={strip}>
                    {TABS.map((k) => <TabsTrigger key={k} value={k}>{t(`energy.settings.tabs.${k}`)}</TabsTrigger>)}
                </TabsList>
                <TabsContent value="tariffs"><TariffsTab admin={admin} /></TabsContent>
                <TabsContent value="factors"><FactorsTab admin={admin} /></TabsContent>
                <TabsContent value="variables"><VariablesTab admin={admin} /></TabsContent>
                <TabsContent value="enpi"><EnpiTab admin={admin} /></TabsContent>
                <TabsContent value="general"><GeneralTab admin={admin} /></TabsContent>
            </Tabs>
        </div>
    );
}
