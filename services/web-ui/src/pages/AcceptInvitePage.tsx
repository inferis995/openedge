import { useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Field, FormError, PasswordInput } from '@/components/ui/field';
import { invitesApi } from '@/api/invites';
import { Loader2 } from '@/components/icons';
import { AuthFrame } from '@/components/auth/AuthFrame';
import { useTranslation } from 'react-i18next';

export default function AcceptInvitePage() {
    const navigate = useNavigate();
    const { t } = useTranslation();
    const [searchParams] = useSearchParams();
    const token = searchParams.get('token') ?? '';

    const [form, setForm] = useState({ username: '', password: '', confirmPassword: '', full_name: '' });
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState('');
    const [done, setDone] = useState(false);

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setError('');

        if (!token) {
            setError(t('acceptInvite.missing_token'));
            return;
        }
        if (form.password !== form.confirmPassword) {
            setError(t('acceptInvite.mismatch'));
            return;
        }
        if (form.password.length < 12) {
            setError(t('acceptInvite.too_short'));
            return;
        }

        setLoading(true);
        try {
            await invitesApi.accept({
                token,
                username: form.username,
                password: form.password,
                full_name: form.full_name || undefined,
            });
            setDone(true);
        } catch (err: unknown) {
            const axiosErr = err as { response?: { data?: { error?: string } } };
            const msg = axiosErr?.response?.data?.error || t('acceptInvite.failed');
            setError(msg);
        } finally {
            setLoading(false);
        }
    };

    if (!token) {
        return (
            <AuthFrame title={t('acceptInvite.title')} description={t('acceptInvite.invalid_link')}>
                <Button className="min-h-11 w-full text-base" onClick={() => navigate('/login')}>{t('acceptInvite.go_login')}</Button>
            </AuthFrame>
        );
    }

    if (done) {
        return (
            <AuthFrame title={t('acceptInvite.done_title')}
                description={<>{t('acceptInvite.done_before')}<strong className="text-foreground">{form.username}</strong>{t('acceptInvite.done_after')}</>}>
                <Button className="min-h-11 w-full text-base" onClick={() => navigate('/login')}>{t('acceptInvite.go_login')}</Button>
            </AuthFrame>
        );
    }

    return (
        <AuthFrame title={t('acceptInvite.title')} description={t('acceptInvite.subtitle')}>
            <form onSubmit={handleSubmit} className="space-y-5">
                <Field label={t('acceptInvite.full_name')} htmlFor="full_name" optional>
                    <Input
                        id="full_name"
                        className="h-11 text-base"
                        placeholder={t('acceptInvite.full_name_placeholder')}
                        value={form.full_name}
                        onChange={(e) => setForm((f) => ({ ...f, full_name: e.target.value }))}
                        autoComplete="name"
                    />
                </Field>
                <Field label={t('acceptInvite.username')} htmlFor="username">
                    <Input
                        id="username"
                        className="h-11 text-base"
                        autoCapitalize="none"
                        placeholder={t('acceptInvite.username_placeholder')}
                        value={form.username}
                        onChange={(e) => setForm((f) => ({ ...f, username: e.target.value }))}
                        autoComplete="username"
                        required
                        minLength={3}
                    />
                </Field>
                <Field label={t('acceptInvite.password')} htmlFor="password">
                    <PasswordInput
                        id="password"
                        className="h-11 text-base"
                        placeholder={t('acceptInvite.password_placeholder')}
                        value={form.password}
                        onChange={(e) => setForm((f) => ({ ...f, password: e.target.value }))}
                        autoComplete="new-password"
                        required
                        minLength={12}
                    />
                </Field>
                <Field label={t('acceptInvite.confirm_password')} htmlFor="confirm">
                    <PasswordInput
                        id="confirm"
                        className="h-11 text-base"
                        placeholder={t('acceptInvite.confirm_placeholder')}
                        value={form.confirmPassword}
                        onChange={(e) => setForm((f) => ({ ...f, confirmPassword: e.target.value }))}
                        autoComplete="new-password"
                        required
                    />
                </Field>
                <FormError>{error}</FormError>
                <Button type="submit" className="min-h-11 w-full text-base" disabled={loading}>
                    {loading && <Loader2 size={18} className="animate-spin" />}
                    {loading ? t('acceptInvite.creating') : t('acceptInvite.submit')}
                </Button>
                <p className="text-sm text-muted-foreground">
                    {t('acceptInvite.have_account')}{' '}
                    <button type="button" className="font-medium text-primary underline-offset-4 hover:underline" onClick={() => navigate('/login')}>
                        {t('acceptInvite.sign_in')}
                    </button>
                </p>
            </form>
        </AuthFrame>
    );
}
