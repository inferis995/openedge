import type { ComponentProps, ReactNode } from 'react';
import { useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { PageHeader } from '@/components/ui/page-header';
import { findSettingsItem, SETTINGS_ROOT } from '@/components/layout/navigation';
import { useNavigation } from '@/hooks/useNavigation';
import { InSettingsContext, useInSettings } from '@/components/settings/settings-area';

/** Marks what it wraps as drawn inside the settings area. */
export function SettingsAreaProvider({ children }: { children: ReactNode }) {
    return <InSettingsContext.Provider value={true}>{children}</InSettingsContext.Provider>;
}

// The menu's hint has no full stop; under a title it reads as a sentence.
const sentence = (hint: string) => (/[.!?]$/.test(hint) ? hint : `${hint}.`);

type Props = Partial<ComponentProps<typeof PageHeader>>;

/**
 * The header of a page that sits in the settings area. Inside the area it
 * reads as every other settings entry: the entry's name from the settings
 * menu (one name per place, the menu's), the page's own one-line description
 * (else the menu's hint), Impostazioni › section as the trail, no icon, the
 * page's actions on the right. Outside the area it is the page's PageHeader,
 * unchanged.
 */
export function SettingsPageHeader({ title, description, icon, breadcrumbs, ...rest }: Props) {
    const { t } = useTranslation();
    const inSettings = useInSettings();
    const { pathname } = useLocation();
    const { settings } = useNavigation();
    const hit = inSettings ? findSettingsItem(settings, pathname) : undefined;
    if (!hit) {
        return <PageHeader title={title ?? ''} description={description} icon={icon} breadcrumbs={breadcrumbs} {...rest} />;
    }
    return (
        <PageHeader
            title={t(hit.item.key)}
            description={description ?? (hit.item.hint ? sentence(t(hit.item.hint)) : undefined)}
            breadcrumbs={[
                { label: t('nav.settings'), to: SETTINGS_ROOT },
                { label: t(hit.section.key), to: hit.section.items[0].path },
            ]}
            {...rest}
        />
    );
}
