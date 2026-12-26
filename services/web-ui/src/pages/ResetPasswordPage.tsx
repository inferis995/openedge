import { useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { ArrowLeft } from '@/components/icons';
import { AuthFrame } from '@/components/auth/AuthFrame';
import { Button } from '@/components/ui/button';
import { Field, FormError, PasswordInput } from '@/components/ui/field';
import { passwordResetApi } from '@/api/passwordReset';
import { useTranslation } from 'react-i18next';

export default function ResetPasswordPage() {
    const { t } = useTranslation();
    const [params] = useSearchParams();
    const token = params.get('token') ?? '';

    const [password, setPassword] = useState('');
    const [confirm, setConfirm] = useState('');
    const [loading, setLoading] = useState(false);
    const [done, setDone] = useState(false);
    const [error, setError] = useState('');

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        if (password !== confirm) {
            setError(t('resetPassword.mismatch'));
            return;
        }
        if (password.length < 12) {
            setError(t('resetPassword.too_short'));
            return;
        }
        setLoading(true);
        setError('');
        try {
            await passwordResetApi.reset(token, password);
            setDone(true);
        } catch (err: unknown) {
            const axiosErr = err as { response?: { data?: { error?: string } } };
            setError(axiosErr.response?.data?.error ?? t('resetPassword.failed'));
        } finally {
            setLoading(false);
        }
    };

    if (!token) {
        return (
            <AuthFrame title={t('resetPassword.title')} description={t('resetPassword.invalid_link')}>
                <Button asChild className="min-h-11 w-full text-base"><Link to="/forgot-password">{t('resetPassword.request_new')}</Link></Button>
            </AuthFrame>
        );
    }

    if (done) {
        return (
            <AuthFrame title={t('resetPassword.done_title')} description={t('resetPassword.done_desc')}>
                <Button asChild className="min-h-11 w-full text-base"><Link to="/login">{t('resetPassword.go_login')}</Link></Button>
            </AuthFrame>
        );
    }

    return (
        <AuthFrame title={t('resetPassword.title')} description={t('resetPassword.subtitle')}>
            <form onSubmit={handleSubmit} className="space-y-5">
                <Field label={t('resetPassword.new_password')} htmlFor="password">
                    <PasswordInput
                        id="password"
                        autoComplete="new-password"
                        className="h-11 text-base"
                        placeholder={t('resetPassword.password_placeholder')}
                        value={password}
                        onChange={e => setPassword(e.target.value)}
                        required
                        autoFocus
                    />
                </Field>
                <Field label={t('resetPassword.confirm_password')} htmlFor="confirm">
                    <PasswordInput
                        id="confirm"
                        autoComplete="new-password"
                        className="h-11 text-base"
                        placeholder={t('resetPassword.confirm_placeholder')}
                        value={confirm}
                        onChange={e => setConfirm(e.target.value)}
                        required
                    />
                </Field>
                <FormError>{error}</FormError>
                <Button type="submit" className="min-h-11 w-full text-base" disabled={loading || !password || !confirm}>
                    {loading ? t('resetPassword.updating') : t('resetPassword.submit')}
                </Button>
                <Button asChild variant="ghost" className="min-h-11 w-full text-muted-foreground">
                    <Link to="/login"><ArrowLeft size={16} /> {t('resetPassword.back_to_login')}</Link>
                </Button>
            </form>
        </AuthFrame>
    );
}
