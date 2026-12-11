// An organization's identity provider for single sign-on over OpenID
// Connect (docs/modules/SSO.md): issuer with discovery, client, claim
// mapping, groups → roles, policy. The client secret is write-only.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Copy, Plus, Trash2 } from 'lucide-react';

import { ssoApi, type SSOConfig, type SSOConfigInput, type SSORole, type SSOTestResult } from '@/api/sso';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';

type Preset = 'keycloak' | 'entra' | 'google' | 'okta' | 'generic';

// What each provider usually needs; the administrator fills in the rest.
const PRESETS: Record<Preset, Partial<SSOConfigInput>> = {
    keycloak: {
        issuer_url: 'https://keycloak.example.com/realms/openedge', groups_claim: 'groups',
        username_claim: 'preferred_username', require_verified_email: true,
    },
    entra: {
        issuer_url: 'https://login.microsoftonline.com/<tenant-id>/v2.0', groups_claim: 'groups',
        username_claim: 'preferred_username', require_verified_email: false,
    },
    google: {
        issuer_url: 'https://accounts.google.com', groups_claim: '', role_mappings: [],
        username_claim: 'email', require_verified_email: true,
    },
    okta: {
        issuer_url: 'https://<org>.okta.com', groups_claim: 'groups',
        scopes: ['openid', 'email', 'profile', 'groups'], require_verified_email: true,
    },
    generic: {},
};

const ROLES: SSORole[] = ['admin', 'assessor', 'user'];

function toInput(c: SSOConfig): SSOConfigInput {
    return {
        enabled: c.enabled, slug: c.slug, issuer_url: c.issuer_url, client_id: c.client_id,
        scopes: c.scopes, allowed_domains: c.allowed_domains, email_claim: c.email_claim,
        name_claim: c.name_claim, username_claim: c.username_claim, groups_claim: c.groups_claim,
        role_mappings: c.role_mappings ?? [], default_role: c.default_role, auto_provision: c.auto_provision,
        sso_required: c.sso_required, require_verified_email: c.require_verified_email,
        callback_name: c.callback_name, client_secret: '',
    };
}

export function OidcSettingsPanel({ orgId }: { orgId: number }) {
    const { data } = useQuery({ queryKey: ['sso-config', orgId], queryFn: () => ssoApi.get(orgId) });
    if (!data) return null;
    // Keyed by the stored version: a save or a removal starts the form afresh.
    return <OidcForm key={`${orgId}-${data.configured}-${data.config.updated_at ?? ''}`} orgId={orgId} data={data} />;
}

function OidcForm({ orgId, data }: { orgId: number; data: Awaited<ReturnType<typeof ssoApi.get>> }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [form, setForm] = useState<SSOConfigInput>(() => {
        const f = toInput(data.config);
        if (!data.configured) f.enabled = true;
        return f;
    });
    const [domains, setDomains] = useState(() => data.config.allowed_domains.join(', '));
    const [scopes, setScopes] = useState(() => data.config.scopes.join(' '));
    const [test, setTest] = useState<SSOTestResult | null>(null);
    const set = <K extends keyof SSOConfigInput>(k: K, v: SSOConfigInput[K]) => setForm(f => ({ ...f, [k]: v }));

    const payload = (): SSOConfigInput => ({
        ...form,
        allowed_domains: domains.split(/[\s,;]+/).map(d => d.trim()).filter(Boolean),
        scopes: scopes.split(/\s+/).filter(Boolean),
        role_mappings: form.role_mappings.filter(m => m.group.trim()),
    });
    const refresh = () => qc.invalidateQueries({ queryKey: ['sso-config', orgId] });

    const save = useMutation({
        mutationFn: () => ssoApi.save(orgId, payload()),
        onSuccess: () => { showApiSuccess(t('oidc.saved')); void refresh(); },
        onError: (e) => showApiError(e, t('oidc.save_failed')),
    });
    const runTest = useMutation({
        mutationFn: () => ssoApi.test(orgId, payload()),
        onSuccess: (r) => setTest(r),
        onError: (e) => showApiError(e, t('oidc.test_failed')),
    });
    const remove = useMutation({
        mutationFn: () => ssoApi.remove(orgId),
        onSuccess: () => { showApiSuccess(t('oidc.removed')); void refresh(); },
        onError: (e) => showApiError(e),
    });

    const applyPreset = (p: Preset) => {
        const v = PRESETS[p];
        setForm(f => ({ ...f, ...v }));
        if (v.scopes) setScopes(v.scopes.join(' '));
    };

    const field = (k: 'issuer_url' | 'client_id' | 'slug' | 'email_claim' | 'name_claim' | 'username_claim' | 'groups_claim', label: string, hint?: string, placeholder?: string) => (
        <div className="space-y-1.5">
            <Label htmlFor={`oidc-${k}`} className="text-xs">{label}</Label>
            <Input id={`oidc-${k}`} value={form[k]} placeholder={placeholder} autoComplete="off"
                onChange={e => set(k, e.target.value)} />
            {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
    const toggle = (k: 'enabled' | 'auto_provision' | 'require_verified_email' | 'sso_required', hint: string) => (
        <div className="flex items-start justify-between gap-4">
            <div className="space-y-0.5">
                <Label htmlFor={`oidc-${k}`}>{t(`oidc.${k}`)}</Label>
                <p className="text-xs text-muted-foreground">{hint}</p>
            </div>
            <Switch id={`oidc-${k}`} checked={form[k]} onCheckedChange={v => set(k, v)} />
        </div>
    );
    const roleLabel = (r: SSORole) => t(`oidc.role_${r}`);
    const selectCls = 'h-10 w-full rounded-md border border-input bg-background px-3 text-sm';

    return (
        <SettingsCard
            title={t('oidc.title')}
            description={t('oidc.description')}
            footer={<>
                {data.configured && (
                    <Button variant="ghost" className="text-destructive" disabled={remove.isPending}
                        onClick={async () => {
                            if (await confirmAction({ title: t('oidc.remove_title'), description: t('oidc.remove_desc'), confirmLabel: t('oidc.remove'), destructive: true })) remove.mutate();
                        }}>
                        <Trash2 className="mr-1 h-4 w-4" />{t('oidc.remove')}
                    </Button>
                )}
                <Button variant="outline" disabled={runTest.isPending || !form.issuer_url || !form.client_id} onClick={() => runTest.mutate()}>
                    {t('oidc.test')}
                </Button>
                <Button disabled={save.isPending || !form.issuer_url || !form.client_id} onClick={() => save.mutate()}>
                    {t('oidc.save')}
                </Button>
            </>}
        >
            <div className="space-y-6">
                {!data.configured && (
                    <div className="space-y-2">
                        <p className="text-sm text-muted-foreground">{t('oidc.not_configured')}</p>
                        <div className="flex flex-wrap items-center gap-2">
                            <span className="text-xs text-muted-foreground">{t('oidc.presets')}</span>
                            {(Object.keys(PRESETS) as Preset[]).map(p => (
                                <Button key={p} size="sm" variant="outline" onClick={() => applyPreset(p)}>{t(`oidc.preset_${p}`)}</Button>
                            ))}
                        </div>
                    </div>
                )}

                {toggle('enabled', t('oidc.enabled_hint'))}

                <div className="space-y-1.5">
                    <Label className="text-xs">{t('oidc.redirect_uri')}</Label>
                    <div className="flex items-center gap-2">
                        <code className="flex-1 truncate rounded bg-muted px-2 py-1.5 text-xs">{data.redirect_uri}</code>
                        <Button size="icon" variant="ghost" aria-label={t('oidc.copy')}
                            onClick={() => { void navigator.clipboard?.writeText(data.redirect_uri); showApiSuccess(t('oidc.copied')); }}>
                            <Copy className="h-4 w-4" />
                        </Button>
                    </div>
                </div>

                <div className="grid gap-4 sm:grid-cols-2">
                    {field('issuer_url', t('oidc.issuer_url'), t('oidc.issuer_hint', { path: '/.well-known/openid-configuration' }), 'https://idp.example.com/realms/openedge')}
                    {field('client_id', t('oidc.client_id'))}
                    <div className="space-y-1.5">
                        <Label htmlFor="oidc-secret" className="text-xs">{t('oidc.client_secret')}</Label>
                        <Input id="oidc-secret" type="password" autoComplete="new-password" value={form.client_secret ?? ''}
                            disabled={!data.encryption_key_configured}
                            placeholder={data.config.has_client_secret ? t('oidc.client_secret_keep') : t('oidc.client_secret_none')}
                            onChange={e => set('client_secret', e.target.value)} />
                        {!data.encryption_key_configured && <p className="text-xs text-destructive">{t('oidc.encryption_key_missing')}</p>}
                    </div>
                    <div className="space-y-1.5">
                        <Label htmlFor="oidc-scopes" className="text-xs">{t('oidc.scopes')}</Label>
                        <Input id="oidc-scopes" value={scopes} onChange={e => setScopes(e.target.value)} />
                    </div>
                    <div className="space-y-1.5">
                        <Label htmlFor="oidc-domains" className="text-xs">{t('oidc.allowed_domains')}</Label>
                        <Input id="oidc-domains" value={domains} placeholder="acme.it, acme.com" onChange={e => setDomains(e.target.value)} />
                        <p className="text-xs text-muted-foreground">{t('oidc.allowed_domains_hint')}</p>
                    </div>
                    {field('slug', t('oidc.slug'), t('oidc.slug_hint'), 'acme')}
                </div>

                {test && (
                    <div className={`rounded-md border p-3 text-xs ${test.ok ? 'border-status-good/30 bg-status-good/10' : 'border-destructive/30 bg-destructive/10 text-destructive'}`}>
                        {test.ok && test.discovery ? (
                            <div className="space-y-1">
                                <p className="font-medium">{t('oidc.test_ok', { issuer: test.discovery.issuer })}</p>
                                <p className="break-all text-muted-foreground">{test.discovery.authorization_endpoint}</p>
                                {(test.warnings ?? []).map(w => <p key={w}>⚠ {w}</p>)}
                            </div>
                        ) : <p className="break-all">{t('oidc.test_failed')}: {test.error}</p>}
                    </div>
                )}

                <div className="space-y-3">
                    <p className="text-sm font-medium">{t('oidc.claims')}</p>
                    <div className="grid gap-4 sm:grid-cols-2">
                        {field('email_claim', t('oidc.email_claim'))}
                        {field('name_claim', t('oidc.name_claim'))}
                        {field('username_claim', t('oidc.username_claim'))}
                        {field('groups_claim', t('oidc.groups_claim'), t('oidc.groups_claim_hint'), 'groups')}
                    </div>
                </div>

                <div className="space-y-3">
                    <div>
                        <p className="text-sm font-medium">{t('oidc.role_mappings')}</p>
                        <p className="text-xs text-muted-foreground">{t('oidc.role_mappings_hint')}</p>
                    </div>
                    {form.role_mappings.map((m, i) => (
                        <div key={i} className="flex flex-col gap-2 sm:flex-row sm:items-center">
                            <Input aria-label={t('oidc.group')} placeholder={t('oidc.group')} value={m.group}
                                onChange={e => set('role_mappings', form.role_mappings.map((x, j) => j === i ? { ...x, group: e.target.value } : x))} />
                            <select aria-label={t('oidc.role')} className={`${selectCls} sm:w-64`} value={m.role}
                                onChange={e => set('role_mappings', form.role_mappings.map((x, j) => j === i ? { ...x, role: e.target.value as SSORole } : x))}>
                                {ROLES.map(r => <option key={r} value={r}>{roleLabel(r)}</option>)}
                            </select>
                            <Button size="icon" variant="ghost" aria-label={t('oidc.remove')}
                                onClick={() => set('role_mappings', form.role_mappings.filter((_, j) => j !== i))}>
                                <Trash2 className="h-4 w-4" />
                            </Button>
                        </div>
                    ))}
                    <Button size="sm" variant="outline" onClick={() => set('role_mappings', [...form.role_mappings, { group: '', role: 'user' }])}>
                        <Plus className="mr-1 h-4 w-4" />{t('oidc.add_mapping')}
                    </Button>
                    <div className="space-y-1.5 sm:max-w-sm">
                        <Label htmlFor="oidc-default-role" className="text-xs">{t('oidc.default_role')}</Label>
                        <select id="oidc-default-role" className={selectCls} value={form.default_role}
                            onChange={e => set('default_role', e.target.value as SSORole | '')}>
                            {ROLES.map(r => <option key={r} value={r}>{roleLabel(r)}</option>)}
                            <option value="">{t('oidc.default_role_deny')}</option>
                        </select>
                    </div>
                </div>

                <div className="space-y-4">
                    {toggle('auto_provision', t('oidc.auto_provision_hint'))}
                    {toggle('require_verified_email', t('oidc.require_verified_email_hint'))}
                    {toggle('sso_required', t('oidc.sso_required_hint'))}
                </div>
            </div>
        </SettingsCard>
    );
}
