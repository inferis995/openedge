import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Info } from '@/components/icons';

import { useSignatureStore } from '@/lib/signature';
import { useAuthStore } from '@/stores/useAuthStore';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Field, FormError, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { NativeSelect } from '@/components/ui/native-select';
import { recordName } from './auditRecord';
import Hash from './Hash';

/**
 * The electronic signature dialog (21 CFR Part 11 §11.50, §11.200): the
 * signer's printed name, the meaning of the signature, the password and,
 * with MFA, the code, entered again inside the action. Mounted once, in the
 * layout; any request that needs a signature opens it (lib/signature.ts).
 */
export default function SignatureDialog() {
    const request = useSignatureStore((s) => s.request);
    // A fresh form for every request: nothing typed for one signature is
    // left in the next.
    return request ? <SignatureForm key={request.id} /> : null;
}

function SignatureForm() {
    const { t, i18n } = useTranslation();
    const request = useSignatureStore((s) => s.request);
    const settle = useSignatureStore((s) => s.settle);
    const user = useAuthStore((s) => s.user);
    const [password, setPassword] = useState('');
    const [totp, setTotp] = useState('');
    const [meaning, setMeaning] = useState(request?.meanings[0] ?? '');
    const [reason, setReason] = useState('');

    if (!request) return null;
    const actionName = request.action_name ? (i18n.language.startsWith('it') ? request.action_name.it : request.action_name.en) : request.action;
    const printed = user?.full_name || user?.username || '';
    const ready = password !== '' && meaning !== '' && (!request.mfa || totp.length >= 6);
    const submit = () => {
        if (ready) settle({ password, totp: totp.trim(), meaning, reason: reason.trim() });
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open) settle(null); }}>
            <DialogContent className="sm:max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('compliance.sign.title')}</DialogTitle>
                    <DialogDescription>{t('compliance.sign.subtitle', { action: actionName })}</DialogDescription>
                </DialogHeader>
                <DetailList>
                    <DetailItem label={t('compliance.sign.signer')}><strong className="font-semibold">{printed}</strong> <span className="text-muted-foreground">({user?.username})</span></DetailItem>
                    {request.record_type && <DetailItem label={t('compliance.sign.record')}>{recordName(request.record_type, t)} {request.record_id && t('compliance.audit.id_n', { id: request.record_id })}</DetailItem>}
                    {request.record_hash && <DetailItem label={t('compliance.sign.hash')}><Hash value={request.record_hash} full /></DetailItem>}
                </DetailList>
                {request.two_person && <Alert variant="info"><Info /><p>{t('compliance.sign.two_person')}</p></Alert>}
                <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); submit(); }}>
                    <Field label={t('compliance.sign.meaning')} htmlFor="sig-meaning">
                        <NativeSelect id="sig-meaning" className="w-full" value={meaning} onChange={(e) => setMeaning(e.target.value)}>
                            {request.meanings.map((m) => <option key={m} value={m}>{t(`compliance.meaning.${m}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('compliance.sign.reason')} htmlFor="sig-reason" optional>
                        <Textarea id="sig-reason" rows={2} maxLength={1000} value={reason} onChange={(e) => setReason(e.target.value)} />
                    </Field>
                    <Field label={t('compliance.sign.password')} htmlFor="sig-password">
                        <PasswordInput id="sig-password" autoComplete="current-password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
                    </Field>
                    {request.mfa && (
                        <Field label={t('compliance.sign.totp')} htmlFor="sig-totp" hint={t('compliance.sign.totp_hint')}>
                            <Input id="sig-totp" className="w-40" inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={totp} onChange={(e) => setTotp(e.target.value.replace(/\D/g, ''))} />
                        </Field>
                    )}
                    <FormError>{request.error}</FormError>
                    <p className="text-sm text-muted-foreground">{t('compliance.sign.statement', { name: printed, meaning: meaning ? t(`compliance.meaning.${meaning}`) : '' })}</p>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => settle(null)}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!ready}>{t('compliance.sign.submit')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
