import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import apiClient from '@/api/client';
import { profileApi } from '@/api/profile';
import { RecoveryCodes } from '@/components/auth/RecoveryCodes';
import { CopyField } from '@/components/settings/CopyField';
import PushSettings from '@/components/settings/PushSettings';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { showApiError } from '@/lib/api-error-handler';
import { useAuthStore } from '@/stores/useAuthStore';

export default function ProfilePage() {
    const { t } = useTranslation();
    return (
        <div className="max-w-4xl space-y-6">
            <PageHeader title={t('profilePage.title')} description={t('profilePage.subtitle')} />
            <AccountCard />
            <PasswordCard />
            <MfaCard />
            {/* Push notifications on this and the user's other devices (docs/modules/MOBILE.md) */}
            <PushSettings />
        </div>
    );
}

function AccountCard() {
    const { t } = useTranslation();
    const { data: profile, isLoading, error, refetch } = useQuery({ queryKey: ['profile'], queryFn: profileApi.get });
    if (isLoading) return <PageSkeleton variant="form" rows={2} />;
    if (!profile) return <ErrorState error={error} onRetry={() => void refetch()} />;
    const role = profile.role === 'admin' ? t('nav.admin_role') : profile.role === 'user' ? t('nav.user_role') : profile.role;
    const notSet = <span className="font-normal text-muted-foreground">{t('profilePage.not_set')}</span>;
    return (
        <SettingsCard title={t('profilePage.account')} description={t('profilePage.account_desc')}>
            <DetailList columns={2}>
                <DetailItem label={t('profilePage.full_name')}>{profile.full_name || notSet}</DetailItem>
                <DetailItem label={t('profilePage.username')}>{profile.username}</DetailItem>
                <DetailItem label={t('profilePage.email')} className="md:border-b-0">{profile.email || notSet}</DetailItem>
                <DetailItem label={t('profilePage.role')}>{role}</DetailItem>
            </DetailList>
        </SettingsCard>
    );
}

function PasswordCard() {
    const { t } = useTranslation();
    const [oldPw, setOldPw] = useState('');
    const [newPw, setNewPw] = useState('');
    const [confirmPw, setConfirmPw] = useState('');
    const [pwError, setPwError] = useState('');
    const [pwSuccess, setPwSuccess] = useState(false);

    const changePw = useMutation({
        mutationFn: () => profileApi.changePassword(oldPw, newPw),
        onSuccess: (res) => {
            // The change retires every session of this account, this one
            // included: carry on with the token the server hands back.
            const { user, login } = useAuthStore.getState();
            if (res.token && user) login(res.token, user);
            setPwSuccess(true);
            setOldPw(''); setNewPw(''); setConfirmPw('');
            setTimeout(() => setPwSuccess(false), 3000);
        },
        onError: (err: unknown) => {
            const axiosErr = err as { response?: { data?: { error?: string } } };
            setPwError(axiosErr.response?.data?.error ?? t('profilePage.pw_failed'));
        },
    });

    const submit = (e: FormEvent) => {
        e.preventDefault();
        setPwError('');
        if (newPw !== confirmPw) { setPwError(t('profilePage.pw_mismatch')); return; }
        if (newPw.length < 12) { setPwError(t('profilePage.pw_too_short')); return; }
        changePw.mutate();
    };

    return (
        <form onSubmit={submit}>
            <SettingsCard title={t('profilePage.change_password')} description={t('profilePage.pw_desc')}
                footer={
                    <>
                        {pwSuccess && <p role="status" className="text-sm font-medium sm:mr-auto">{t('profilePage.pw_updated')}</p>}
                        <Button type="submit" disabled={changePw.isPending || !oldPw || !newPw || !confirmPw}>
                            {changePw.isPending ? t('profilePage.updating') : t('profilePage.update_password')}
                        </Button>
                    </>
                }>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('profilePage.current_password')} htmlFor="old-pw" className="sm:col-start-1">
                        <PasswordInput id="old-pw" autoComplete="current-password" required value={oldPw} onChange={(e) => setOldPw(e.target.value)} />
                    </Field>
                    <Field label={t('profilePage.new_password')} htmlFor="new-pw" hint={t('profilePage.new_password_placeholder')} className="sm:col-start-1">
                        <PasswordInput id="new-pw" autoComplete="new-password" required minLength={12} value={newPw} onChange={(e) => setNewPw(e.target.value)} />
                    </Field>
                    <Field label={t('profilePage.confirm_password')} htmlFor="confirm-pw">
                        <PasswordInput id="confirm-pw" autoComplete="new-password" required value={confirmPw} onChange={(e) => setConfirmPw(e.target.value)} />
                    </Field>
                    <FormError className="sm:col-span-2">{pwError}</FormError>
                </div>
            </SettingsCard>
        </form>
    );
}

interface MfaSetup { secret: string; qr_url: string; qr_png?: string }

function MfaCard() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const status = useQuery({
        queryKey: ['mfa-status'],
        queryFn: async () => (await apiClient.get<{ mfa_enabled: boolean }>('/auth/mfa/status')).data,
    });
    const enabled = status.data?.mfa_enabled;
    const [setup, setSetup] = useState<MfaSetup | null>(null);
    const [turningOff, setTurningOff] = useState(false);
    const [note, setNote] = useState('');
    // Shown once: after enabling, or after generating a new set.
    const [codes, setCodes] = useState<string[] | null>(null);
    const known = (mfa_enabled: boolean) => qc.setQueryData(['mfa-status'], { mfa_enabled });

    const startSetup = async () => {
        setNote('');
        try {
            setSetup((await apiClient.post('/auth/mfa/setup')).data);
        } catch (e) {
            showApiError(e);
        }
    };
    const regenerate = async () => {
        try {
            const r = await apiClient.post('/auth/mfa/recovery-codes');
            setCodes(r.data?.recovery_codes ?? null);
            setNote('');
        } catch (e) {
            showApiError(e);
        }
    };

    // Not known is not "off": the user would think the account unprotected.
    if (status.isLoading) return <PageSkeleton variant="form" rows={1} />;
    if (enabled === undefined) {
        return <ErrorState title={t('profilePage.mfa_unknown')} error={status.error} onRetry={() => void status.refetch()} />;
    }

    return (
        <SettingsCard title={t('profilePage.mfa_title')} description={t(enabled ? 'profilePage.mfa_protected' : 'profilePage.mfa_intro')}
            actions={
                <>
                    <StatusBadge tone={enabled ? 'good' : 'neutral'}>{enabled ? t('profilePage.mfa_on') : t('profilePage.mfa_off')}</StatusBadge>
                    {!enabled && !setup && <Button variant="outline" size="sm" className="max-sm:hidden" onClick={() => void startSetup()}>{t('profilePage.mfa_setup')}</Button>}
                </>
            }>
            {(note || enabled || setup) ? (
                <div className="space-y-4">
                    {note && <p role="status" className="text-sm font-medium">{t(note)}</p>}
                    {!enabled && !setup && <Button variant="outline" className="w-full sm:hidden" onClick={() => void startSetup()}>{t('profilePage.mfa_setup')}</Button>}
                    {!enabled && setup && (
                        <MfaSetupForm setup={setup} onCancel={() => setSetup(null)}
                            onEnabled={(c) => { setCodes(c); known(true); setSetup(null); setNote('profilePage.mfa_enabled_ok'); }} />
                    )}
                    {enabled && codes && (
                        <div className="max-w-md space-y-4">
                            <RecoveryCodes codes={codes} />
                            <Button onClick={() => setCodes(null)}>{t('mfa.saved_them')}</Button>
                        </div>
                    )}
                    {enabled && (
                        <div className="divide-y border-t">
                            {!codes && (
                                <Row text={t('mfa.regenerate_hint')}>
                                    <Button variant="outline" size="sm" onClick={() => void regenerate()}>{t('mfa.regenerate')}</Button>
                                </Row>
                            )}
                            <Row text={t('profilePage.mfa_disable_hint')}>
                                <Button variant="outline" size="sm" onClick={() => setTurningOff(true)}>{t('profilePage.mfa_disable')}</Button>
                            </Row>
                        </div>
                    )}
                </div>
            ) : <Button variant="outline" className="w-full sm:hidden" onClick={() => void startSetup()}>{t('profilePage.mfa_setup')}</Button>}
            {turningOff && (
                <DisableMfaDialog onClose={() => setTurningOff(false)}
                    onDisabled={() => { known(false); setCodes(null); setTurningOff(false); setNote('profilePage.mfa_disabled_ok'); }} />
            )}
        </SettingsCard>
    );
}

const Row = ({ text, children }: { text: string; children: React.ReactNode }) => (
    <div className="flex flex-col gap-3 py-3 last:pb-0 sm:flex-row sm:items-center sm:justify-between sm:gap-6">
        <p className="max-w-[60ch] text-sm">{text}</p>
        <div className="shrink-0">{children}</div>
    </div>
);

/** The QR code (drawn by the server: the secret goes nowhere else), the key for who cannot scan it, the first code. */
function MfaSetupForm({ setup, onEnabled, onCancel }: { setup: MfaSetup; onEnabled: (codes: string[] | null) => void; onCancel: () => void }) {
    const { t } = useTranslation();
    const [code, setCode] = useState('');
    const [bad, setBad] = useState(false);
    const enable = async (e: FormEvent) => {
        e.preventDefault();
        if (code.length !== 6) return;
        try {
            const r = await apiClient.post('/auth/mfa/enable', { code });
            onEnabled(Array.isArray(r.data?.recovery_codes) ? r.data.recovery_codes : null);
        } catch {
            setBad(true);
        }
    };
    return (
        <form className="grid gap-6 border-t pt-4 sm:grid-cols-[auto_minmax(0,1fr)]" onSubmit={(e) => void enable(e)}>
            {setup.qr_png && (
                <img src={setup.qr_png} alt={t('profilePage.mfa_qr_alt')} width={184} height={184} className="mx-auto size-46 rounded-md border bg-white p-2" />
            )}
            <div className="space-y-4">
                <p className="text-sm">{t('profilePage.mfa_scan')}</p>
                <Field label={t('profilePage.mfa_manual_key')} htmlFor="mfa-key">
                    <CopyField id="mfa-key" value={setup.secret} label={t('profilePage.mfa_manual_key')} />
                </Field>
                <Field label={t('profilePage.mfa_code_placeholder')} htmlFor="mfa-code" error={bad ? t('profilePage.mfa_bad_code') : undefined}>
                    <Input id="mfa-code" type="text" inputMode="numeric" maxLength={6} autoComplete="one-time-code" className="w-32 text-base"
                        value={code} onChange={(e) => { setCode(e.target.value.replace(/\D/g, '')); setBad(false); }} />
                </Field>
                <div className="flex gap-2">
                    <Button type="submit" disabled={code.length !== 6}>{t('profilePage.mfa_enable')}</Button>
                    <Button type="button" variant="outline" onClick={onCancel}>{t('common.cancel')}</Button>
                </div>
            </div>
        </form>
    );
}

function DisableMfaDialog({ onClose, onDisabled }: { onClose: () => void; onDisabled: () => void }) {
    const { t } = useTranslation();
    const [password, setPassword] = useState('');
    const [bad, setBad] = useState(false);
    const [busy, setBusy] = useState(false);
    const disable = async (e: FormEvent) => {
        e.preventDefault();
        setBusy(true);
        try {
            await apiClient.delete('/auth/mfa/disable', { data: { password } });
            onDisabled();
        } catch {
            setBad(true);
            setBusy(false);
        }
    };
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>{t('profilePage.mfa_disable_title')}</DialogTitle>
                    <DialogDescription>{t('profilePage.mfa_disable_desc')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-6" onSubmit={(e) => void disable(e)}>
                    <Field label={t('profilePage.current_password')} htmlFor="mfa-off-pw" error={bad ? t('profilePage.mfa_bad_password') : undefined}>
                        <PasswordInput id="mfa-off-pw" autoComplete="current-password" autoFocus value={password}
                            onChange={(e) => { setPassword(e.target.value); setBad(false); }} />
                    </Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" variant="destructive" disabled={!password || busy}>{t('profilePage.mfa_disable')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
