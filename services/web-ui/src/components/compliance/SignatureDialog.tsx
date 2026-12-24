import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { PenLine, ShieldCheck } from '@/components/icons';

import { useSignatureStore } from '@/lib/signature';
import { useAuthStore } from '@/stores/useAuthStore';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { NativeSelect } from '@/components/ui/native-select';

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
                    <DialogTitle className="flex items-center gap-2"><PenLine size={18} /> {t('compliance.sign.title')}</DialogTitle>
                    <DialogDescription>{t('compliance.sign.subtitle', { action: actionName })}</DialogDescription>
                </DialogHeader>
                <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); submit(); }}>
                    <div className="rounded-md border bg-muted/40 p-3 text-sm">
                        <div><span className="text-muted-foreground">{t('compliance.sign.signer')}:</span> <strong>{printed}</strong> ({user?.username})</div>
                        {request.record_type && (
                            <div><span className="text-muted-foreground">{t('compliance.sign.record')}:</span> {request.record_type} #{request.record_id}</div>
                        )}
                        {request.record_hash && (
                            <div className="truncate font-mono text-xs text-muted-foreground" title={request.record_hash}>sha256 {request.record_hash}</div>
                        )}
                        {request.two_person && <div className="mt-1 text-xs text-status-warning">{t('compliance.sign.two_person')}</div>}
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="sig-meaning">{t('compliance.sign.meaning')}</Label>
                        <NativeSelect id="sig-meaning" className="w-full" value={meaning}
                            onChange={(e) => setMeaning(e.target.value)}>
                            {request.meanings.map((m) => <option key={m} value={m}>{t(`compliance.meaning.${m}`)}</option>)}
                        </NativeSelect>
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="sig-password">{t('compliance.sign.password')}</Label>
                        <Input id="sig-password" type="password" autoComplete="current-password" autoFocus value={password}
                            onChange={(e) => setPassword(e.target.value)} />
                    </div>
                    {request.mfa && (
                        <div className="space-y-1">
                            <Label htmlFor="sig-totp">{t('compliance.sign.totp')}</Label>
                            <Input id="sig-totp" inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={totp}
                                onChange={(e) => setTotp(e.target.value.replace(/\D/g, ''))} />
                        </div>
                    )}
                    <div className="space-y-1">
                        <Label htmlFor="sig-reason">{t('compliance.sign.reason')}</Label>
                        <Textarea id="sig-reason" rows={2} maxLength={1000} value={reason} onChange={(e) => setReason(e.target.value)} />
                    </div>
                    {request.error && <p className="text-sm text-status-critical" role="alert">{request.error}</p>}
                    <p className="flex gap-2 text-xs text-muted-foreground">
                        <ShieldCheck size={16} className="mt-0.5 shrink-0" />
                        {t('compliance.sign.statement', { name: printed, meaning: meaning ? t(`compliance.meaning.${meaning}`) : '' })}
                    </p>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => settle(null)}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!ready} className="gap-2"><PenLine size={16} /> {t('compliance.sign.submit')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
