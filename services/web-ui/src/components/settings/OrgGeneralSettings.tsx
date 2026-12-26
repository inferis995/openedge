import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { TimezoneField } from '@/components/settings/TimezoneField';
import { isValidTimeZone } from '@/components/settings/timezones';
import { OrgLogoField } from '@/components/OrgLogoField';
import { cn } from '@/lib/utils';
import { useOrganizations } from '@/hooks/useOrganizations';
import { refreshOrgAccent } from '@/hooks/useOrgTheme';
import { useOrgLogo } from '@/hooks/useOrgLogo';
import { useThemeStore } from '@/stores/useThemeStore';
import { Organization } from '@/types';

// design-ok: colours an organization can pick for itself, data and not style
const SWATCHES = ['#e0ff00', '#ff7a00', '#2f81f7', '#22c55e', '#000000', '#ffffff'];
const HEX = /^#[0-9a-f]{6}$/i;

/** The organization's logo if it has one, its initial over its colour otherwise. */
export function OrgMark({ org }: { org: Organization }) {
    const { data: logo } = useOrgLogo(org.id);
    if (logo) {
        return (
            <span className="flex h-9 w-14 shrink-0 items-center justify-center overflow-hidden rounded-md border bg-card p-1">
                <img src={logo} alt="" className="max-h-full max-w-full object-contain" />
            </span>
        );
    }
    return (
        <span aria-hidden className="flex size-9 shrink-0 items-center justify-center rounded-md border bg-muted font-semibold"
            style={org.theme_color ? { boxShadow: `inset 0 -3px 0 ${org.theme_color}` } : undefined}>
            {org.name.trim().charAt(0).toUpperCase()}
        </span>
    );
}

export function SavedNote() {
    const { t } = useTranslation();
    return <p className="text-sm text-muted-foreground sm:mr-auto">{t('orgSettings.saved_instantly')}</p>;
}

/** Name and colour, saved together; the logo is saved as soon as it is chosen. */
export function OrgGeneralSection({ org }: { org: Organization }) {
    const { t } = useTranslation();
    const { update, isUpdating } = useOrganizations();
    const [name, setName] = useState(org.name);
    const [color, setColor] = useState(org.theme_color || '');
    const [hex, setHex] = useState(org.theme_color || '');
    const [timezone, setTimezone] = useState(org.timezone || '');

    const dirty = name.trim() !== org.name || color !== (org.theme_color || '') || timezone.trim() !== (org.timezone || '');
    const nameError = name.trim() === '' ? t('settingsUx.org.err_name') : undefined;
    const valid = !nameError && (color === '' || HEX.test(color)) && (timezone.trim() === '' || isValidTimeZone(timezone));
    const pick = (c: string) => { setColor(c); setHex(c); };

    const save = async () => {
        if (!dirty || !valid) return;
        await update({ id: org.id, data: { name: name.trim(), theme_color: color, timezone: timezone.trim() } });
        // The new colour applies at once everywhere (and lands in the cache).
        refreshOrgAccent(org.id, useThemeStore.getState().theme === 'dark');
    };
    const reset = () => { setName(org.name); pick(org.theme_color || ''); setTimezone(org.timezone || ''); };

    return (
        <div className="space-y-6">
            <SettingsCard
                title={t('settingsUx.tz.identity_title')}
                description={t('orgSettings.identity_desc')}
                footer={<SaveBar className="w-full" dirty={dirty} valid={valid} saving={isUpdating}
                    onSave={() => void save()} onReset={reset} />}
            >
                <div className="divide-y">
                    <SettingsField id="org-name" label={t('common.name')} help={t('settingsUx.org.name_help')}>
                        <Input id="org-name" value={name} onChange={(e) => setName(e.target.value)} className="max-w-md"
                            aria-invalid={!!nameError} onKeyDown={(e) => e.key === 'Enter' && void save()} />
                        {nameError && <p className="mt-1.5 text-xs font-medium text-status-critical" role="alert">{nameError}</p>}
                    </SettingsField>

                    <SettingsField label={t('organizationsPage.accent_title')} help={t('organizationsPage.accent_help')}>
                        <div className="flex flex-wrap items-center gap-2">
                            <button type="button" onClick={() => pick('')} aria-pressed={color === ''}
                                className={cn('h-9 rounded-md border px-3 text-sm transition-colors max-sm:h-11',
                                    color === '' ? 'border-primary bg-primary/10 font-medium' : 'bg-card hover:bg-accent')}>
                                {t('orgSettings.color_default')}
                            </button>
                            {SWATCHES.map((c) => (
                                <button key={c} type="button" title={c} aria-label={c} aria-pressed={color.toLowerCase() === c} onClick={() => pick(c)}
                                    className={cn('size-9 shrink-0 rounded-md border border-input max-sm:size-11',
                                        color.toLowerCase() === c && 'ring-2 ring-ring ring-offset-2 ring-offset-card')}
                                    style={{ backgroundColor: c }} />
                            ))}
                        </div>
                        <div className="mt-3 flex items-center gap-2">
                            {/* design-ok: where the picker opens when no colour is chosen yet */}
                            <Input type="color" aria-label={t('orgSettings.color_custom')} className="w-14 shrink-0 cursor-pointer p-1" value={HEX.test(color) ? color : '#2f81f7'}
                                onChange={(e) => pick(e.target.value)} />
                            {/* design-ok: an example of what to type */}
                            <Input value={hex} placeholder="#2f81f7" maxLength={7} spellCheck={false} className="w-32 font-mono"
                                aria-label={t('orgSettings.color_custom')} aria-invalid={hex !== '' && !HEX.test(hex)}
                                onChange={(e) => {
                                    const v = e.target.value.trim();
                                    setHex(v);
                                    if (v === '' || HEX.test(v)) setColor(v.toLowerCase());
                                }} />
                        </div>
                        {hex !== '' && !HEX.test(hex) && <p className="mt-1.5 text-xs font-medium text-status-critical" role="alert">{t('settingsUx.org.err_color')}</p>}
                    </SettingsField>

                    <SettingsField id="org-timezone" label={t('settingsUx.tz.label')} help={t('settingsUx.tz.org_help')}>
                        <TimezoneField id="org-timezone" value={timezone} onChange={setTimezone} fallback={t('settingsUx.tz.server')} />
                    </SettingsField>
                </div>
            </SettingsCard>

            <SettingsCard title={t('organizationsPage.logo')} description={t('organizationsPage.logo_hint')}
                footer={<SavedNote />}>
                <OrgLogoField orgId={org.id} />
            </SettingsCard>
        </div>
    );
}

