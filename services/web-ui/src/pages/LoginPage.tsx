import { useState, useEffect, useRef } from 'react';
import { useNavigate, Link, useLocation } from 'react-router-dom';
import { useAuthStore } from '@/stores/useAuthStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Field, FormError, PasswordInput } from '@/components/ui/field';
import { ArrowLeft, Loader2 } from '@/components/icons';
import { AuthFrame } from '@/components/auth/AuthFrame';
import { useTranslation } from 'react-i18next';
import { RecoveryCodes } from '@/components/auth/RecoveryCodes';
import { homePath } from '@/lib/homePath';
import { ssoLoginUrl } from '@/api/sso';
import { clearSSOSession } from '@/lib/ssoBootstrap';

const LoginPage = () => {
    const { t } = useTranslation();
    const [username, setUsername] = useState('');
    const [password, setPassword] = useState('');
    const [error, setError] = useState('');
    const [loading, setLoading] = useState(false);
    const [ssoWho, setSsoWho] = useState('');
    const [showSsoInput, setShowSsoInput] = useState(false);
    // A refused single sign-on comes back as /login#sso_error=<code>.
    const [ssoError] = useState(() => {
        const code = new URLSearchParams(window.location.hash.replace(/^#/, '')).get('sso_error');
        if (code) window.history.replaceState({}, '', window.location.pathname);
        return code;
    });
    const [mfaStep, setMfaStep] = useState(false);
    const [mfaToken, setMfaToken] = useState('');
    const [mfaCode, setMfaCode] = useState('');
    // A recovery code (XXXX-XXXX-XXXX) instead of the authenticator's six digits.
    const [useRecovery, setUseRecovery] = useState(false);
    // Enrolment: the organization requires MFA and this user has none yet.
    const [setupToken, setSetupToken] = useState('');
    const [enroll, setEnroll] = useState<{ secret: string; qr_png?: string } | null>(null);
    const [pendingLogin, setPendingLogin] = useState<{ token: string; user: Parameters<ReturnType<typeof useAuthStore.getState>['login']>[1]; codes: string[] } | null>(null);
    const mfaInputRef = useRef<HTMLInputElement>(null);
    const navigate = useNavigate();
    const location = useLocation();
    const { login, isAuthenticated } = useAuthStore();
    // Where to go once signed in: the page that sent here (a tap on a push
    // notification opens /alarms/42 and lands on the sign-in when the session
    // expired), else the home — the mobile one on a phone.
    const from = (location.state as { from?: { pathname?: string; search?: string } } | null)?.from;
    const target = from?.pathname && from.pathname !== '/login' ? from.pathname + (from.search ?? '') : homePath();

    // The SSO callback token is consumed at app boot by consumeSSOToken()
    // (src/lib/ssoBootstrap.ts) — it has to happen before the router mounts,
    // because RequireAuth's redirect to /login discards the URL fragment the
    // token arrives in. Here we only need to leave the login page once that
    // bootstrap has established a session.
    useEffect(() => {
        if (isAuthenticated()) {
            navigate(target, { replace: true });
        }
    }, [isAuthenticated, navigate, target]);

    const handleSSOLogin = () => {
        if (!ssoWho.trim()) {
            setShowSsoInput(true);
            return;
        }
        window.location.href = ssoLoginUrl(ssoWho);
    };

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setError('');
        setLoading(true);
        clearSSOSession();

        try {
            const response = await fetch('/api/auth/login', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ username, password }),
            });

            if (!response.ok) {
                const body = await response.json().catch(() => ({}));
                if (body.code === 'sso_required') {
                    // The organization signs in with its identity provider.
                    setShowSsoInput(true);
                    throw new Error(t('oidc.sso_required_login'));
                }
                throw new Error(body.error || t('login.invalid_credentials'));
            }

            const data = await response.json();

            if (data.mfa_required) {
                setMfaToken(data.mfa_token);
                setMfaStep(true);
                setTimeout(() => mfaInputRef.current?.focus(), 100);
                return;
            }
            if (data.mfa_setup_required && data.mfa_setup_token) {
                // The organization requires MFA: set it up now, then sign in.
                const start = await fetch('/api/auth/mfa/enroll/start', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ mfa_setup_token: data.mfa_setup_token }),
                });
                const body = await start.json().catch(() => ({}));
                if (!start.ok) throw new Error(body.error || t('mfa.enroll_failed'));
                setSetupToken(data.mfa_setup_token);
                setEnroll({ secret: body.secret, qr_png: body.qr_png });
                setMfaCode('');
                setTimeout(() => mfaInputRef.current?.focus(), 100);
                return;
            }
            if (!data.token) throw new Error(t('login.invalid_credentials'));

            login(data.token, data.user);
            navigate(target, { replace: true });
        } catch (err: unknown) {
            setError(err instanceof Error ? err.message : t('login.invalid_credentials'));
        } finally {
            setLoading(false);
        }
    };

    const handleMFASubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setError('');
        setLoading(true);
        try {
            const response = enroll
                ? await fetch('/api/auth/mfa/enroll/finish', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ mfa_setup_token: setupToken, code: mfaCode }),
                })
                : await fetch('/api/auth/mfa/verify', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ mfa_token: mfaToken, code: mfaCode.trim().toUpperCase() }),
                });
            if (!response.ok) {
                const body = await response.json().catch(() => ({}));
                throw new Error(body.error || t('login.mfa_invalid'));
            }
            const data = await response.json();
            if (enroll && Array.isArray(data.recovery_codes) && data.recovery_codes.length) {
                // Shown once, before entering: they are the way back in without the phone.
                setPendingLogin({ token: data.token, user: data.user, codes: data.recovery_codes });
                return;
            }
            login(data.token, data.user);
            navigate(target, { replace: true });
        } catch (err: unknown) {
            setError(err instanceof Error ? err.message : t('login.mfa_invalid'));
            setMfaCode('');
            mfaInputRef.current?.focus();
        } finally {
            setLoading(false);
        }
    };

    const resetMfa = () => {
        setMfaStep(false); setEnroll(null); setSetupToken(''); setPendingLogin(null);
        setUseRecovery(false); setMfaCode(''); setError('');
    };
    const codeOk = useRecovery ? /^[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}$/i.test(mfaCode.trim()) : mfaCode.length === 6;

    if (mfaStep || enroll || pendingLogin) {
        return (
            <AuthFrame
                title={pendingLogin ? t('mfa.enrolled_title') : enroll ? t('mfa.enroll_title') : t('login.mfa_title')}
                description={pendingLogin ? t('mfa.enrolled_desc') : enroll ? t('mfa.enroll_desc') : useRecovery ? t('mfa.recovery_login_desc') : t('login.mfa_desc')}
            >
                    {pendingLogin ? (
                        <div className="space-y-5">
                            <RecoveryCodes codes={pendingLogin.codes} />
                            <Button className="w-full min-h-11" onClick={() => { login(pendingLogin.token, pendingLogin.user); navigate(target, { replace: true }); }}>
                                {t('mfa.continue')}
                            </Button>
                        </div>
                    ) : (
                    <form className="space-y-5" onSubmit={handleMFASubmit}>
                        {enroll && (
                            <div className="space-y-3">
                                {enroll.qr_png && (
                                    <div className="flex justify-center">
                                        <img src={enroll.qr_png} alt={t('profilePage.mfa_qr_alt')} className="size-44 rounded-lg border bg-white p-2" />
                                    </div>
                                )}
                                <div className="grid gap-1">
                                    <Label>{t('profilePage.mfa_manual_key')}</Label>
                                    <code className="select-all break-all rounded-md bg-muted px-3 py-2 text-xs">{enroll.secret}</code>
                                </div>
                            </div>
                        )}
                        <div className="grid gap-2">
                            <Label htmlFor="mfa-code">{useRecovery ? t('mfa.recovery_code') : t('login.mfa_code')}</Label>
                            <Input
                                id="mfa-code"
                                ref={mfaInputRef}
                                type="text"
                                inputMode={useRecovery ? 'text' : 'numeric'}
                                maxLength={useRecovery ? 14 : 6}
                                placeholder={useRecovery ? 'XXXX-XXXX-XXXX' : '000000'}
                                value={mfaCode}
                                onChange={e => setMfaCode(useRecovery
                                    ? e.target.value.toUpperCase().replace(/[^0-9A-F-]/g, '')
                                    : e.target.value.replace(/\D/g, ''))}
                                className="h-12 text-center text-2xl font-semibold tracking-[0.2em]"
                                autoComplete="one-time-code"
                            />
                        </div>
                        {error && (
                            <p role="alert" className="text-sm font-medium text-status-critical">{error}</p>
                        )}
                        <Button type="submit" className="w-full min-h-11" disabled={loading || !codeOk}>
                            {loading ? <Loader2 size={18} className="animate-spin" /> : enroll ? t('mfa.enroll_confirm') : t('login.mfa_verify')}
                        </Button>
                        {!enroll && (
                            <Button type="button" variant="ghost" className="min-h-11 w-full"
                                onClick={() => { setUseRecovery(v => !v); setMfaCode(''); setError(''); setTimeout(() => mfaInputRef.current?.focus(), 50); }}>
                                {useRecovery ? t('mfa.use_app') : t('mfa.use_recovery')}
                            </Button>
                        )}
                        <Button type="button" variant="ghost" className="min-h-11 w-full text-muted-foreground" onClick={resetMfa}>
                            <ArrowLeft size={16} /> {t('login.back_to_login')}
                        </Button>
                    </form>
                    )}
            </AuthFrame>
        );
    }

    return (
        <AuthFrame title={t('login.banner')} description={t('login.banner_sub')}>
            <form className="space-y-5" onSubmit={handleSubmit}>
                <div className="grid gap-1.5">
                    <Label htmlFor="username">{t('login.username')}</Label>
                    <Input
                        id="username"
                        type="text"
                        required
                        autoComplete="username"
                        autoCapitalize="none"
                        autoCorrect="off"
                        spellCheck={false}
                        className="h-11 text-base"
                        value={username}
                        onChange={(e) => setUsername(e.target.value)}
                    />
                </div>
                <Field label={t('login.password')} htmlFor="password" action={
                    <Link to="/forgot-password" className="text-sm text-primary underline-offset-4 hover:underline">{t('login.forgot')}</Link>
                }>
                    <PasswordInput
                        id="password"
                        required
                        autoComplete="current-password"
                        className="h-11 text-base"
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                    />
                </Field>

                <FormError className="animate-shake">{error}</FormError>

                <Button type="submit" className="min-h-11 w-full text-base" disabled={loading}>
                    {loading ? <Loader2 size={18} className="animate-spin" aria-label={t('login.sign_in')} /> : t('login.sign_in')}
                </Button>

                {/* Single sign-on: the organization's identity provider. */}
                <div className="space-y-3 border-t pt-5">
                    <FormError>{ssoError && t(`oidc.error.${ssoError}`, { defaultValue: t('oidc.error.sso_failed') })}</FormError>
                    {showSsoInput && (
                        <div className="grid gap-1.5">
                            <Label htmlFor="sso-who">{t('oidc.login_who')}</Label>
                            <Input
                                id="sso-who"
                                type="text"
                                autoComplete="email"
                                autoCapitalize="none"
                                spellCheck={false}
                                placeholder={t('oidc.login_who_placeholder')}
                                className="h-11 text-base"
                                value={ssoWho}
                                onChange={(e) => setSsoWho(e.target.value)}
                                onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); handleSSOLogin(); } }}
                                autoFocus
                            />
                        </div>
                    )}
                    <Button type="button" variant="outline" className="min-h-11 w-full" onClick={handleSSOLogin}>
                        {showSsoInput ? t('oidc.login_continue') : t('oidc.login_button')}
                    </Button>
                </div>
            </form>
        </AuthFrame>
    );
};

export default LoginPage;
