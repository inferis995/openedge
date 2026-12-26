// An organization's identity provider for single sign-on over OpenID
// Connect (docs/modules/SSO.md): issuer with discovery, client, claim
// mapping, roles from groups, policy. The client secret is write-only.
import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertCircle, AlertTriangle, CheckCircle2, Plus, X } from '@/components/icons';

import { ssoApi, type SSOConfig, type SSOConfigInput, type SSORole, type SSOTestResult } from '@/api/sso';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { CopyField } from '@/components/settings/CopyField';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field, PasswordInput } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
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
    const { data, error, refetch } = useQuery({ queryKey: ['sso-config', orgId], queryFn: () => ssoApi.get(orgId) });
    if (!data) return error ? <ErrorState error={error} onRetry={() => void refetch()} /> : <PageSkeleton variant="form" rows={3} />;
    // Keyed by the stored version: a save or a removal starts the form afresh.
    return <OidcForm key={`${orgId}-${data.configured}-${data.config.updated_at ?? ''}`} orgId={orgId} data={data} />;
}

/** A part of the form: what it decides on the left, its fields on the right. */
function Group({ title, hint, children }: { title: ReactNode; hint?: ReactNode; children: ReactNode }) {
    return (
        <section className="grid gap-x-8 gap-y-4 py-6 first:pt-0 last:pb-0 md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]">
            <div className="space-y-1">
                <h3 className="text-sm font-semibold">{title}</h3>
                {hint && <p className="text-sm text-muted-foreground">{hint}</p>}
            </div>
            <div className="min-w-0 space-y-4">{children}</div>
        </section>
    );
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
    // Nothing stored yet: first the provider, then its fields.
    const [started, setStarted] = useState(data.configured);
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
        setStarted(true);
    };

    const field = (k: 'issuer_url' | 'client_id' | 'slug' | 'email_claim' | 'name_claim' | 'username_claim' | 'groups_claim', label: string, hint?: string, placeholder?: string, className?: string) => (
        <Field label={label} htmlFor={`oidc-${k}`} hint={hint} className={className}>
            <Input id={`oidc-${k}`} value={form[k]} placeholder={placeholder} autoComplete="off" onChange={e => set(k, e.target.value)} />
        </Field>
    );
    const toggle = (k: 'enabled' | 'auto_provision' | 'require_verified_email' | 'sso_required', hint: string) => (
        <div className="flex items-start justify-between gap-6">
            <div className="space-y-0.5">
                <Label htmlFor={`oidc-${k}`}>{t(`oidc.${k}`)}</Label>
                <p className="text-sm text-muted-foreground">{hint}</p>
            </div>
            <Switch id={`oidc-${k}`} checked={form[k]} onCheckedChange={v => set(k, v)} className="mt-0.5 shrink-0" />
        </div>
    );
    const roleLabel = (r: SSORole) => t(`oidc.role_${r}`);
    const complete = !!form.issuer_url && !!form.client_id;
    const askRemove = async () => {
        if (await confirmAction({ title: t('oidc.remove_title'), description: t('oidc.remove_desc'), confirmLabel: t('oidc.remove'), destructive: true })) remove.mutate();
    };

    if (!started) {
        return (
            <SettingsCard title={t('oidc.title')} description={t('oidc.description')}>
                <p className="pb-2 text-sm font-medium">{t('oidc.presets')}</p>
                <div className="flex flex-wrap gap-2">
                    {(Object.keys(PRESETS) as Preset[]).map(p => (
                        <Button key={p} variant="outline" onClick={() => applyPreset(p)}>{t(`oidc.preset_${p}`)}</Button>
                    ))}
                </div>
            </SettingsCard>
        );
    }

    return (
        <SettingsCard
            title={t('oidc.title')}
            description={t('oidc.description')}
            actions={data.configured && <MoreActions size="sm" actions={[{ id: 'remove', label: t('oidc.remove_action'), destructive: true, disabled: remove.isPending, onSelect: () => void askRemove() }]} />}
            footer={<>
                {!complete && <p className="text-sm text-muted-foreground sm:mr-auto">{t('oidc.incomplete')}</p>}
                {!data.configured && <Button variant="outline" onClick={() => setStarted(false)}>{t('common.cancel')}</Button>}
                <Button variant="outline" disabled={runTest.isPending || !complete} onClick={() => runTest.mutate()}>{t('oidc.test')}</Button>
                <Button disabled={save.isPending || !complete} onClick={() => save.mutate()}>{t('oidc.save')}</Button>
            </>}
        >
            <div className="divide-y">
                <Group title={t('oidc.group_provider')} hint={t('oidc.group_provider_hint')}>
                    {toggle('enabled', t('oidc.enabled_hint'))}
                    <Field label={t('oidc.redirect_uri')} htmlFor="oidc-redirect">
                        <CopyField id="oidc-redirect" value={data.redirect_uri} label={t('oidc.redirect_uri')} />
                    </Field>
                    <div className="grid gap-4 sm:grid-cols-2">
                        {field('issuer_url', t('oidc.issuer_url'), t('oidc.issuer_hint', { path: '/.well-known/openid-configuration' }), 'https://idp.example.com/realms/openedge', 'sm:col-span-2')}
                        {field('client_id', t('oidc.client_id'))}
                        <Field label={t('oidc.client_secret')} htmlFor="oidc-secret" error={data.encryption_key_configured ? undefined : t('oidc.encryption_key_missing')}
                            hint={data.config.has_client_secret ? t('oidc.client_secret_keep') : t('oidc.client_secret_none')}>
                            <PasswordInput id="oidc-secret" autoComplete="new-password" value={form.client_secret ?? ''}
                                disabled={!data.encryption_key_configured} onChange={e => set('client_secret', e.target.value)} />
                        </Field>
                        <Field label={t('oidc.scopes')} htmlFor="oidc-scopes" className="sm:col-span-2">
                            <Input id="oidc-scopes" value={scopes} onChange={e => setScopes(e.target.value)} />
                        </Field>
                    </div>
                    {test && (test.ok && test.discovery ? (
                        <Alert variant={(test.warnings ?? []).length > 0 ? 'warning' : 'success'}>
                            {(test.warnings ?? []).length > 0 ? <AlertTriangle aria-hidden /> : <CheckCircle2 aria-hidden />}
                            <AlertTitle className="break-all">{t('oidc.test_ok', { issuer: test.discovery.issuer })}</AlertTitle>
                            <AlertDescription>
                                <p className="break-all">{test.discovery.authorization_endpoint}</p>
                                {(test.warnings ?? []).map(w => <p key={w}>{w}</p>)}
                            </AlertDescription>
                        </Alert>
                    ) : (
                        <Alert variant="destructive">
                            <AlertCircle aria-hidden />
                            <AlertTitle>{t('oidc.test_failed')}</AlertTitle>
                            <AlertDescription className="break-all">{test.error}</AlertDescription>
                        </Alert>
                    ))}
                </Group>

                <Group title={t('oidc.group_people')}>
                    <Field label={t('oidc.allowed_domains')} htmlFor="oidc-domains" hint={t('oidc.allowed_domains_hint')}>
                        <Input id="oidc-domains" value={domains} placeholder="acme.it, acme.com" onChange={e => setDomains(e.target.value)} />
                    </Field>
                    {field('slug', t('oidc.slug'), t('oidc.slug_hint'), 'acme', 'max-w-sm')}
                    {toggle('auto_provision', t('oidc.auto_provision_hint'))}
                    {toggle('require_verified_email', t('oidc.require_verified_email_hint'))}
                    {toggle('sso_required', t('oidc.sso_required_hint'))}
                </Group>

                <Group title={t('oidc.role_mappings')} hint={t('oidc.role_mappings_hint')}>
                    {form.role_mappings.length > 0 && (
                        <div className="space-y-2">
                            {form.role_mappings.map((m, i) => (
                                <div key={i} className="flex items-center gap-2">
                                    <Input aria-label={t('oidc.group')} placeholder={t('oidc.group')} value={m.group} className="min-w-0 flex-1"
                                        onChange={e => set('role_mappings', form.role_mappings.map((x, j) => j === i ? { ...x, group: e.target.value } : x))} />
                                    <NativeSelect aria-label={t('oidc.role')} className="min-w-0 flex-1" value={m.role}
                                        onChange={e => set('role_mappings', form.role_mappings.map((x, j) => j === i ? { ...x, role: e.target.value as SSORole } : x))}>
                                        {ROLES.map(r => <option key={r} value={r}>{roleLabel(r)}</option>)}
                                    </NativeSelect>
                                    <IconButton icon={X} label={t('oidc.remove')} onClick={() => set('role_mappings', form.role_mappings.filter((_, j) => j !== i))} />
                                </div>
                            ))}
                        </div>
                    )}
                    <Button size="sm" variant="outline" onClick={() => set('role_mappings', [...form.role_mappings, { group: '', role: 'user' }])}>
                        <Plus className="size-4" aria-hidden />{t('oidc.add_mapping')}
                    </Button>
                    <Field label={t('oidc.default_role')} htmlFor="oidc-default-role" className="max-w-sm">
                        <NativeSelect id="oidc-default-role" className="w-full" value={form.default_role}
                            onChange={e => set('default_role', e.target.value as SSORole | '')}>
                            {ROLES.map(r => <option key={r} value={r}>{roleLabel(r)}</option>)}
                            <option value="">{t('oidc.default_role_deny')}</option>
                        </NativeSelect>
                    </Field>
                </Group>

                <Group title={t('oidc.claims')} hint={t('oidc.claims_hint')}>
                    <div className="grid gap-4 sm:grid-cols-2">
                        {field('email_claim', t('oidc.email_claim'))}
                        {field('name_claim', t('oidc.name_claim'))}
                        {field('username_claim', t('oidc.username_claim'))}
                        {field('groups_claim', t('oidc.groups_claim'), t('oidc.groups_claim_hint'), 'groups')}
                    </div>
                </Group>
            </div>
        </SettingsCard>
    );
}
