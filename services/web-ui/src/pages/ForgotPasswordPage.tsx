import { useState } from 'react';
import { Link } from 'react-router-dom';
import { ArrowLeft } from '@/components/icons';
import { AuthFrame } from '@/components/auth/AuthFrame';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Field, FormError } from '@/components/ui/field';
import { passwordResetApi } from '@/api/passwordReset';
import { useTranslation } from 'react-i18next';

export default function ForgotPasswordPage() {
    const { t } = useTranslation();
    const [email, setEmail] = useState('');
    const [loading, setLoading] = useState(false);
    const [sent, setSent] = useState(false);
    const [error, setError] = useState('');

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault();
        setLoading(true);
        setError('');
        try {
            await passwordResetApi.forgot(email);
            setSent(true);
        } catch {
            setError(t('forgotPassword.failed'));
        } finally {
            setLoading(false);
        }
    };

    const back = (
        <Button asChild variant="ghost" className="min-h-11 w-full text-muted-foreground">
            <Link to="/login"><ArrowLeft size={16} /> {t('forgotPassword.back_to_login')}</Link>
        </Button>
    );

    if (sent) {
        return (
            <AuthFrame title={t('forgotPassword.sent_title')}
                description={<>{t('forgotPassword.sent_before')}<strong className="text-foreground">{email}</strong>{t('forgotPassword.sent_after')}</>}>
                {back}
            </AuthFrame>
        );
    }

    return (
        <AuthFrame title={t('forgotPassword.title')} description={t('forgotPassword.subtitle')}>
            <form onSubmit={handleSubmit} className="space-y-5">
                <Field label={t('forgotPassword.email_label')} htmlFor="email">
                    <Input
                        id="email"
                        type="text"
                        autoCapitalize="none"
                        className="h-11 text-base"
                        placeholder={t('forgotPassword.email_placeholder')}
                        value={email}
                        onChange={e => setEmail(e.target.value)}
                        required
                        autoFocus
                    />
                </Field>
                <FormError>{error}</FormError>
                <Button type="submit" className="min-h-11 w-full text-base" disabled={loading || !email}>
                    {loading ? t('forgotPassword.sending') : t('forgotPassword.send')}
                </Button>
                {back}
            </form>
        </AuthFrame>
    );
}
