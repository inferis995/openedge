import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Building2 } from 'lucide-react';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar } from '@/components/settings/SettingsForm';
import { OrgLogoField } from '@/components/OrgLogoField';
import { useOrganizations } from '@/hooks/useOrganizations';
import { refreshOrgAccent } from '@/hooks/useOrgTheme';
import { useOrgLogo } from '@/hooks/useOrgLogo';
import { useThemeStore } from '@/stores/useThemeStore';
import { Organization } from '@/types';

// The pieces of an organization's settings. The page that held them
// (pages/OrgSettingsPage) is now the settings area (/settings/…); the old
// address /organizations/:id/settings redirects there.

const SWATCHES = ['#e0ff00', '#ff7a00', '#2f81f7', '#22c55e', '#000000', '#ffffff'];
const HEX = /^#[0-9a-f]{6}$/i;

/** The organization's logo if it has one, its initial in its colour otherwise. */
export function OrgMark({ org }: { org: Organization }) {
    const { data: logo } = useOrgLogo(org.id);
    if (logo) {
        return (
            <div className="flex h-12 w-12 shrink-0 items-center justify-center overflow-hidden rounded-lg border bg-card p-1">
                <img src={logo} alt="" className="max-h-full max-w-full object-contain" />
            </div>
        );
    }
    return (
        <div className="flex h-12 w-12 shrink-0 items-center justify-center rounded-lg border bg-muted text-lg font-semibold"
            style={org.theme_color ? { boxShadow: `inset 0 -3px 0 ${org.theme_color}` } : undefined}>
            {org.name.trim().charAt(0).toUpperCase() || <Building2 className="size-5" />}
        </div>
    );
}

export function SavedNote() {
    const { t } = useTranslation();
    return <p className="text-xs text-muted-foreground sm:mr-auto">{t('orgSettings.saved_instantly')}</p>;
}

/** Name and colour, saved together; the logo is saved as soon as it is chosen. */
export function OrgGeneralSection({ org }: { org: Organization }) {
    const { t } = useTranslation();
    const { update, isUpdating } = useOrganizations();
    const [name, setName] = useState(org.name);
    const [color, setColor] = useState(org.theme_color || '');
    const [hex, setHex] = useState(org.theme_color || '');

    const dirty = name.trim() !== org.name || color !== (org.theme_color || '');
    const valid = name.trim() !== '' && (color === '' || HEX.test(color));
    const pick = (c: string) => { setColor(c); setHex(c); };

    const save = async () => {
        if (!dirty || !valid) return;
        await update({ id: org.id, data: { name: name.trim(), theme_color: color } });
        // The new colour applies at once everywhere (and lands in the cache).
        refreshOrgAccent(org.id, useThemeStore.getState().theme === 'dark');
    };
    const reset = () => { setName(org.name); pick(org.theme_color || ''); };

    return (
        <div className="space-y-6">
            <SettingsCard
                title={t('orgSettings.identity_title')}
                description={t('orgSettings.identity_desc')}
                footer={<SaveBar className="w-full" dirty={dirty} valid={valid} saving={isUpdating}
                    onSave={() => void save()} onReset={reset} />}
            >
                <div className="space-y-6">
                    <div className="space-y-1.5 sm:max-w-md">
                        <Label htmlFor="org-name">{t('common.name')}</Label>
                        <Input id="org-name" value={name} onChange={(e) => setName(e.target.value)}
                            onKeyDown={(e) => e.key === 'Enter' && void save()} />
                    </div>

                    <div className="space-y-2">
                        <Label>{t('organizationsPage.accent_title')}</Label>
                        <div className="flex flex-wrap items-center gap-1.5 sm:gap-2">
                            <button type="button" onClick={() => pick('')}
                                className={`h-8 sm:h-9 rounded-full border px-3 text-xs font-medium transition-colors ${color === '' ? 'border-foreground bg-muted' : 'hover:bg-muted'}`}>
                                {t('orgSettings.color_default')}
                            </button>
                            {SWATCHES.map((c) => (
                                <button key={c} type="button" title={c} aria-label={c} onClick={() => pick(c)}
                                    className={`size-8 sm:size-9 shrink-0 rounded-full border-2 transition-transform ${color.toLowerCase() === c ? 'scale-110 border-foreground' : 'border-border'}`}
                                    style={{ backgroundColor: c }} />
                            ))}
                        </div>
                        <div className="flex items-center gap-2">
                            <Input type="color" aria-label={t('orgSettings.color_custom')}
                                className="h-10 w-14 shrink-0 cursor-pointer p-1"
                                value={HEX.test(color) ? color : '#e0ff00'}
                                onChange={(e) => pick(e.target.value)} />
                            <Input value={hex} placeholder="#e0ff00" maxLength={7} spellCheck={false}
                                aria-label={t('orgSettings.color_custom')}
                                className={`w-32 font-mono ${hex !== '' && !HEX.test(hex) ? 'border-destructive' : ''}`}
                                onChange={(e) => {
                                    const v = e.target.value.trim();
                                    setHex(v);
                                    if (v === '' || HEX.test(v)) setColor(v.toLowerCase());
                                }} />
                        </div>
                        <p className="text-xs text-muted-foreground">{t('organizationsPage.accent_help')}</p>
                    </div>
                </div>
            </SettingsCard>

            <SettingsCard title={t('organizationsPage.logo')} description={t('organizationsPage.logo_hint')}
                footer={<SavedNote />}>
                <OrgLogoField orgId={org.id} />
            </SettingsCard>
        </div>
    );
}

