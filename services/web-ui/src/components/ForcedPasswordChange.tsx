import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { profileApi } from '@/api/profile';
import { AuthFrame } from '@/components/auth/AuthFrame';
import { Button } from '@/components/ui/button';
import { Field, FormError, PasswordInput } from '@/components/ui/field';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * What an account still on the default password sees instead of any page.
 *
 * The server refuses every other request from such a session
 * (middleware.RequireAuth), so showing the application would only show
 * errors. On success the server hands back a token without the restriction
 * and the user carries on where they were.
 */
export default function ForcedPasswordChange() {
    const { t } = useTranslation();
    const { user, token, login, logout } = useAuthStore();
    const [oldPw, setOldPw] = useState('');
    const [newPw, setNewPw] = useState('');
    const [confirmPw, setConfirmPw] = useState('');
    const [error, setError] = useState<string | null>(null);
    const [busy, setBusy] = useState(false);
    const [relogin, setRelogin] = useState(false);

    const submit = async (e: React.FormEvent) => {
        e.preventDefault();
        setError(null);
        if (newPw !== confirmPw) { setError(t('profilePage.pw_mismatch')); return; }
        if (newPw.length < 12) { setError(t('profilePage.pw_too_short')); return; }
        setBusy(true);
        try {
            const res = await profileApi.changePassword(oldPw, newPw);
            if (res.token && user) {
                login(res.token, { ...user, must_change_password: false });
            } else {
                // No new token: the old one is still confined. Sign in again.
                setRelogin(true);
            }
        } catch (err) {
            const ax = err as { response?: { data?: { error?: string } } };
            setError(ax.response?.data?.error ?? t('profilePage.pw_failed'));
        } finally {
            setBusy(false);
        }
    };

    if (relogin) {
        return (
            <AuthFrame title={t('forcedPassword.title')} description={t('forcedPassword.relogin')}>
                <Button type="button" className="min-h-11 w-full text-base" onClick={logout}>{t('login.sign_in')}</Button>
            </AuthFrame>
        );
    }

    return (
        <AuthFrame title={t('forcedPassword.title')} description={t('forcedPassword.intro')}>
            <form onSubmit={submit} className="space-y-5">
                {/* The password manager needs to know whose password this is. */}
                <input type="text" name="username" autoComplete="username" value={user?.username ?? ''} readOnly hidden />
                {user && (
                    <p className="text-sm text-muted-foreground">{t('forcedPassword.account')} <span className="font-medium text-foreground">{user.username}</span></p>
                )}
                <Field label={t('profilePage.current_password')} htmlFor="fpc-old">
                    <PasswordInput id="fpc-old" autoComplete="current-password" required className="h-11 text-base" value={oldPw} onChange={(e) => setOldPw(e.target.value)} />
                </Field>
                <Field label={t('profilePage.new_password')} htmlFor="fpc-new" hint={t('profilePage.new_password_placeholder')}>
                    <PasswordInput id="fpc-new" autoComplete="new-password" required minLength={12} className="h-11 text-base" value={newPw} onChange={(e) => setNewPw(e.target.value)} />
                </Field>
                <Field label={t('profilePage.confirm_password')} htmlFor="fpc-confirm">
                    <PasswordInput id="fpc-confirm" autoComplete="new-password" required className="h-11 text-base" value={confirmPw} onChange={(e) => setConfirmPw(e.target.value)} />
                </Field>

                <FormError>{error}</FormError>

                <div className="space-y-2">
                    <Button type="submit" className="min-h-11 w-full text-base" disabled={busy || !token}>
                        {busy ? t('profilePage.updating') : t('forcedPassword.submit')}
                    </Button>
                    <Button type="button" variant="ghost" className="min-h-11 w-full" onClick={logout} disabled={busy}>{t('forcedPassword.logout')}</Button>
                </div>
            </form>
        </AuthFrame>
    );
}
