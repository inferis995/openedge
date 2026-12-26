import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Download } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Field, PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { confirmAction } from '@/lib/confirm';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { gatewaysApi, type OpcUaClientCertificate } from '@/api/gateways';
import { showApiError } from '@/lib/api-error-handler';
import { FieldGrid, FormSection } from './formParts';

const MODES = ['None', 'Sign', 'SignAndEncrypt', 'Auto'] as const;
const POLICIES = ['Auto', 'Basic256Sha256', 'Aes128_Sha256_RsaOaep', 'Aes256_Sha256_RsaPss', 'Basic256', 'Basic128Rsa15'] as const;
const AUTH = ['Anonymous', 'Username', 'Certificate'] as const;

export interface OpcUaSecurity {
    security_mode: string;
    security_policy: string;
    /** A server certificate thumbprint to require; empty trusts the first one seen. */
    server_thumbprint: string;
    auth_mode: string;
    username: string;
    password: string;
    cert_file: string;
    key_file: string;
}

interface Props {
    /** The saved gateway, when editing: its client certificate can be shown. */
    gatewayId?: number | null;
    value: OpcUaSecurity;
    onChange: (field: keyof OpcUaSecurity, value: string) => void;
}

/**
 * Who the driver says it is, how the channel to the OPC UA server is secured,
 * and the client certificate the server must trust when it is.
 */
export function OpcUaSecuritySection({ gatewayId, value, onChange }: Props) {
    const { t } = useTranslation();
    const [cert, setCert] = useState<OpcUaClientCertificate | null>(null);
    const [busy, setBusy] = useState(false);
    const signed = !!value.security_mode && value.security_mode !== 'None';
    const secured = signed || value.auth_mode === 'Certificate';

    const showCert = async () => {
        if (!gatewayId) return;
        setBusy(true);
        try {
            setCert(await gatewaysApi.opcuaCertificate(gatewayId));
        } catch (e) {
            showApiError(e, t('gatewaysPage.opcua_cert_failed'));
        } finally {
            setBusy(false);
        }
    };
    const resetTrust = async () => {
        if (!gatewayId) return;
        if (!(await confirmAction({ title: t('gatewaysPage.opcua_server_reset'), description: t('gatewaysPage.opcua_server_reset_confirm') }))) return;
        try {
            await gatewaysApi.resetOpcuaServerTrust(gatewayId);
            setCert(await gatewaysApi.opcuaCertificate(gatewayId));
        } catch (e) {
            showApiError(e, t('gatewaysPage.opcua_cert_failed'));
        }
    };
    const download = async () => {
        if (!gatewayId) return;
        try {
            const blob = await gatewaysApi.opcuaCertificateDer(gatewayId);
            const url = URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = `openedge-gateway-${gatewayId}.der`;
            a.click();
            URL.revokeObjectURL(url);
        } catch (e) {
            showApiError(e, t('gatewaysPage.opcua_cert_failed'));
        }
    };
    const file = (k: 'cert_file' | 'key_file', placeholder: string) => (
        <Field label={t(`gatewaysPage.${k}`)} htmlFor={k} className="col-span-2">
            <Input id={k} value={value[k]} onChange={(e) => onChange(k, e.target.value)} placeholder={placeholder} spellCheck={false} />
        </Field>
    );

    return (
        <FormSection title={t('gatewaysPage.section_security')}>
            <FieldGrid>
                <Field label={t('gatewaysPage.auth_mode')} htmlFor="auth_mode" className="col-span-2">
                    <Select value={value.auth_mode || 'Anonymous'} onValueChange={(v) => onChange('auth_mode', v)}>
                        <SelectTrigger id="auth_mode"><SelectValue placeholder={t('gatewaysPage.select_auth_mode')} /></SelectTrigger>
                        <SelectContent>
                            {AUTH.map((a) => <SelectItem key={a} value={a}>{t(`gatewaysPage.auth_${a.toLowerCase()}`)}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </Field>
                <Field label={t('gatewaysPage.security_mode')} htmlFor="security_mode" className="col-span-2">
                    <Select value={value.security_mode || 'None'} onValueChange={(v) => onChange('security_mode', v)}>
                        <SelectTrigger id="security_mode"><SelectValue /></SelectTrigger>
                        <SelectContent>
                            {MODES.map((m) => <SelectItem key={m} value={m}>{t(`gatewaysPage.security_mode_${m}`)}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </Field>

                {value.auth_mode === 'Username' && (
                    <>
                        <Field label={t('gatewaysPage.username')} htmlFor="username" className="col-span-2">
                            <Input id="username" value={value.username} onChange={(e) => onChange('username', e.target.value)} autoComplete="off" />
                        </Field>
                        <Field label={t('gatewaysPage.password')} htmlFor="password" className="col-span-2">
                            <PasswordInput id="password" value={value.password} onChange={(e) => onChange('password', e.target.value)} autoComplete="new-password" />
                        </Field>
                    </>
                )}
                {value.auth_mode === 'Certificate' && (
                    <>
                        {file('cert_file', '/app/certs/client.pem')}
                        {file('key_file', '/app/certs/client.key')}
                        <p className="col-span-2 text-xs text-muted-foreground sm:col-span-4">{t('gatewaysPage.cert_hint')}</p>
                    </>
                )}

                {signed && (
                    <>
                        <Field label={t('gatewaysPage.security_policy')} htmlFor="security_policy" className="col-span-2">
                            <Select value={value.security_policy || 'Auto'} onValueChange={(v) => onChange('security_policy', v)}>
                                <SelectTrigger id="security_policy"><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    {POLICIES.map((p) => <SelectItem key={p} value={p}>{p === 'Auto' ? t('gatewaysPage.security_policy_auto') : p}</SelectItem>)}
                                </SelectContent>
                            </Select>
                        </Field>
                        <Field label={t('gatewaysPage.opcua_server_thumbprint')} htmlFor="server_thumbprint" optional className="col-span-2"
                            hint={t('gatewaysPage.opcua_server_thumbprint_hint')}>
                            <Input id="server_thumbprint" value={value.server_thumbprint} spellCheck={false} className="font-mono"
                                onChange={(e) => onChange('server_thumbprint', e.target.value)} />
                        </Field>
                    </>
                )}
            </FieldGrid>

            {secured && (
                <div className="space-y-3 border-t pt-3">
                    <div>
                        <p className="text-sm font-medium">{t('gatewaysPage.opcua_cert_title')}</p>
                        <p className="mt-0.5 text-xs text-muted-foreground">
                            {t('gatewaysPage.opcua_cert_hint')}{!gatewayId && ` ${t('gatewaysPage.opcua_cert_after_save')}`}
                        </p>
                    </div>
                    {gatewayId && (
                        <div className="flex flex-wrap items-center gap-2">
                            <Button type="button" variant="outline" size="sm" onClick={download}>
                                <Download size={16} aria-hidden />{t('gatewaysPage.opcua_cert_download')}
                            </Button>
                            {!cert && (
                                <Button type="button" variant="ghost" size="sm" onClick={showCert} disabled={busy}>
                                    {t('gatewaysPage.opcua_cert_show')}
                                </Button>
                            )}
                        </div>
                    )}
                    {cert && (
                        <>
                            <DetailList>
                                <DetailItem label={t('gatewaysPage.opcua_cert_thumbprint')}><span className="break-all font-mono text-xs">{cert.thumbprint}</span></DetailItem>
                                <DetailItem label={t('gatewaysPage.opcua_cert_uri')}><span className="break-all font-mono text-xs">{cert.application_uri}</span></DetailItem>
                                <DetailItem label={t('gatewaysPage.opcua_server_trusted')}>
                                    {cert.server_thumbprint
                                        ? <span className="break-all font-mono text-xs">{cert.server_thumbprint}</span>
                                        : <span className="font-normal">{t('gatewaysPage.opcua_server_none')}</span>}
                                    {cert.server_pinned && <span className="block text-xs font-normal text-muted-foreground">{t('gatewaysPage.opcua_server_pinned')}</span>}
                                </DetailItem>
                            </DetailList>
                            {cert.server_thumbprint && !cert.server_pinned && (
                                <Button type="button" variant="outline" size="sm" onClick={resetTrust}>{t('gatewaysPage.opcua_server_reset')}</Button>
                            )}
                        </>
                    )}
                </div>
            )}
        </FormSection>
    );
}
