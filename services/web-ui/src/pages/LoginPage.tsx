import { useState, useEffect, useRef } from 'react';
import { useNavigate, Link, useLocation } from 'react-router-dom';
import { useAuthStore } from '@/stores/useAuthStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Lock, User as UserIcon, Loader2, Mail, Eye, EyeOff, ShieldCheck, KeyRound } from 'lucide-react';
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
    const [showPassword, setShowPassword] = useState(false);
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
            <div className="flex min-h-dvh items-center justify-center bg-background p-4 pt-[max(1rem,env(safe-area-inset-top))] pb-[max(1rem,env(safe-area-inset-bottom))]">
                <div className="w-full max-w-sm space-y-6 rounded-2xl border bg-card p-6 sm:p-8 shadow-xl">
                    <div className="text-center">
                        <div className="flex justify-center mb-4">
                            <div className="h-14 w-14 rounded-2xl bg-muted flex items-center justify-center">
                                <ShieldCheck className="h-7 w-7" />
                            </div>
                        </div>
                        <h2 className="text-lg font-semibold">{pendingLogin ? t('mfa.enrolled_title') : enroll ? t('mfa.enroll_title') : t('login.mfa_title')}</h2>
                        <p className="mt-1 text-sm text-muted-foreground">
                            {pendingLogin ? t('mfa.enrolled_desc') : enroll ? t('mfa.enroll_desc') : useRecovery ? t('mfa.recovery_login_desc') : t('login.mfa_desc')}
                        </p>
                    </div>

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
                                        <img src={enroll.qr_png} alt={t('profilePage.mfa_qr_alt')} className="h-44 w-44 rounded-lg border bg-white p-2" />
                                    </div>
                                )}
                                <div className="grid gap-1">
                                    <Label className="text-xs text-muted-foreground">{t('profilePage.mfa_manual_key')}</Label>
                                    <code className="select-all break-all rounded-md bg-muted px-3 py-2 text-xs">{enroll.secret}</code>
                                </div>
                            </div>
                        )}
                        <div className="grid gap-2">
                            <Label htmlFor="mfa-code" className="text-xs text-muted-foreground font-medium">{useRecovery ? t('mfa.recovery_code') : t('login.mfa_code')}</Label>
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
                                className="h-12 text-center text-xl tracking-[0.3em] font-mono"
                                autoComplete="one-time-code"
                            />
                        </div>
                        {error && (
                            <p className="text-sm font-medium text-destructive text-center">{error}</p>
                        )}
                        <Button type="submit" className="w-full min-h-11" disabled={loading || !codeOk}>
                            {loading ? <Loader2 className="h-4 w-4 animate-spin" /> : enroll ? t('mfa.enroll_confirm') : t('login.mfa_verify')}
                        </Button>
                        {!enroll && (
                            <button type="button" onClick={() => { setUseRecovery(v => !v); setMfaCode(''); setError(''); setTimeout(() => mfaInputRef.current?.focus(), 50); }}
                                className="w-full min-h-11 text-sm text-muted-foreground hover:text-foreground text-center">
                                {useRecovery ? t('mfa.use_app') : t('mfa.use_recovery')}
                            </button>
                        )}
                        <button type="button" onClick={resetMfa}
                            className="w-full min-h-11 text-sm text-muted-foreground hover:text-foreground text-center transition-colors">
                            ← {t('login.back_to_login')}
                        </button>
                    </form>
                    )}
                </div>
            </div>
        );
    }

    return (
        <div className="flex min-h-dvh items-center justify-center bg-background relative overflow-hidden p-4 pt-[max(1rem,env(safe-area-inset-top))] pb-[max(1rem,env(safe-area-inset-bottom))]">
            {/* HexOS Honeycomb/Geometric background hint could go here, for now solid background */}
            <div className="w-full max-w-md space-y-6 sm:space-y-8 rounded-2xl border bg-card p-6 sm:p-8 shadow-xl relative z-10">
                <div className="text-center">
                    <div className="flex justify-center mb-4">
                        <img src="/avatar.png" alt="OpenEdge" className="h-20 w-20 rounded-2xl object-cover shadow-lg" />
                    </div>
                    <h1 className="text-xl font-semibold tracking-tight">{t('login.banner')}</h1>
                    <p className="mt-1 text-sm text-muted-foreground">{t('login.banner_sub')}</p>
                </div>

                <form className="mt-6 sm:mt-8 space-y-6" onSubmit={handleSubmit}>
                    <div className="space-y-4">
                        <div className="grid gap-2">
                            <Label htmlFor="username" className="text-xs text-muted-foreground font-medium">{t('login.username')}</Label>
                            <div className="relative">
                                <UserIcon className="absolute left-3 top-3.5 h-4 w-4 text-muted-foreground" aria-hidden />
                                <Input
                                    id="username"
                                    type="text"
                                    required
                                    autoComplete="username"
                                    autoCapitalize="none"
                                    autoCorrect="off"
                                    spellCheck={false}
                                    className="pl-10 h-11 text-base md:text-sm"
                                    placeholder="admin"
                                    value={username}
                                    onChange={(e) => setUsername(e.target.value)}
                                />
                            </div>
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="password" className="text-xs text-muted-foreground font-medium">{t('login.password')}</Label>
                            <div className="relative">
                                <Lock className="absolute left-3 top-3.5 h-4 w-4 text-muted-foreground" aria-hidden />
                                <Input
                                    id="password"
                                    type={showPassword ? 'text' : 'password'}
                                    required
                                    autoComplete="current-password"
                                    className="pl-10 pr-12 h-11 text-base md:text-sm"
                                    placeholder="••••••••"
                                    value={password}
                                    onChange={(e) => setPassword(e.target.value)}
                                />
                                <button
                                    type="button"
                                    onClick={() => setShowPassword(v => !v)}
                                    className="absolute right-0 top-0 flex h-11 w-11 items-center justify-center text-muted-foreground hover:text-foreground transition-colors"
                                    aria-label={showPassword ? t('mobile.login.hide_password') : t('mobile.login.show_password')}
                                    aria-pressed={showPassword}
                                >
                                    {showPassword
                                        ? <EyeOff className="h-4 w-4" />
                                        : <Eye className="h-4 w-4" />}
                                </button>
                            </div>
                        </div>
                    </div>

                    {error && (
                        <div className="text-xs font-medium text-destructive text-center flex items-center justify-center gap-2 animate-shake">
                            <div className="w-1.5 h-1.5 rounded-full bg-destructive" />
                            {error}
                        </div>
                    )}

                    <Button
                        type="submit"
                        className="w-full min-h-11 flex items-center justify-center gap-2"
                        disabled={loading}
                    >
                        {loading ? (
                            <Loader2 className="h-4 w-4 animate-spin-slow text-primary-foreground" />
                        ) : (
                            <>
                                <span>{t('login.sign_in')}</span>

                            </>
                        )}
                    </Button>
                    <div className="text-center">
                        <Link to="/forgot-password" className="inline-flex min-h-11 items-center px-2 text-sm text-muted-foreground hover:text-foreground transition-colors">
                            {t('login.forgot')}
                        </Link>
                    </div>

                    {/* SSO / Enterprise Login */}
                    <div className="relative">
                        <div className="absolute inset-0 flex items-center">
                            <div className="w-full border-t border-border" />
                        </div>
                        <div className="relative flex justify-center text-xs">
                            <span className="bg-card px-2 text-muted-foreground font-bold">{t('login.sso_divider')}</span>
                        </div>
                    </div>

                    {ssoError && (
                        <p role="alert" className="text-xs font-medium text-destructive text-center">
                            {t(`oidc.error.${ssoError}`, { defaultValue: t('oidc.error.sso_failed') })}
                        </p>
                    )}

                    {showSsoInput && (
                        <div className="space-y-2">
                            <Label htmlFor="sso-who" className="text-xs text-muted-foreground font-medium">{t('oidc.login_who')}</Label>
                            <div className="relative">
                                <Mail className="absolute left-3 top-3.5 h-4 w-4 text-muted-foreground" aria-hidden />
                                <Input
                                    id="sso-who"
                                    type="text"
                                    autoComplete="email"
                                    autoCapitalize="none"
                                    spellCheck={false}
                                    placeholder={t('oidc.login_who_placeholder')}
                                    className="pl-10 h-11 text-base md:text-sm"
                                    value={ssoWho}
                                    onChange={(e) => setSsoWho(e.target.value)}
                                    onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); handleSSOLogin(); } }}
                                    autoFocus
                                />
                            </div>
                        </div>
                    )}

                    <Button
                        type="button"
                        variant="outline"
                        className="flex w-full min-h-11 items-center justify-center gap-2 text-sm"
                        onClick={handleSSOLogin}
                    >
                        <KeyRound className="h-4 w-4" aria-hidden />
                        {showSsoInput ? t('oidc.login_continue') : t('oidc.login_button')}
                    </Button>
                </form>
            </div>
        </div>
    );
};

export default LoginPage;
