import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Download, ShieldCheck } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { confirmAction } from '@/lib/confirm';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { gatewaysApi, type OpcUaClientCertificate } from '@/api/gateways';
import { showApiError } from '@/lib/api-error-handler';

const MODES = ['None', 'Sign', 'SignAndEncrypt', 'Auto'] as const;
const POLICIES = ['Auto', 'Basic256Sha256', 'Aes128_Sha256_RsaOaep', 'Aes256_Sha256_RsaPss', 'Basic256', 'Basic128Rsa15'] as const;

interface Props {
    /** The saved gateway, when editing: its client certificate can be shown. */
    gatewayId?: number | null;
    mode: string;
    policy: string;
    authMode: string;
    /** A server certificate thumbprint to require; empty trusts the first one seen. */
    serverThumbprint: string;
    onChange: (field: 'security_mode' | 'security_policy' | 'server_thumbprint', value: string) => void;
}

/**
 * How the driver secures its connection to the OPC UA server, and the client
 * certificate the server must trust for a signed or encrypted channel.
 */
export function OpcUaSecuritySection({ gatewayId, mode, policy, authMode, serverThumbprint, onChange }: Props) {
    const { t } = useTranslation();
    const [cert, setCert] = useState<OpcUaClientCertificate | null>(null);
    const [busy, setBusy] = useState(false);
    const secured = (mode && mode !== 'None') || authMode === 'Certificate';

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

    return (
        <div className="grid gap-4 border-t pt-4">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div className="grid gap-2">
                    <Label htmlFor="security_mode">{t('gatewaysPage.security_mode')}</Label>
                    <Select value={mode || 'None'} onValueChange={(v) => onChange('security_mode', v)}>
                        <SelectTrigger id="security_mode"><SelectValue /></SelectTrigger>
                        <SelectContent>
                            {MODES.map(m => <SelectItem key={m} value={m}>{t(`gatewaysPage.security_mode_${m}`)}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </div>
                {mode && mode !== 'None' && (
                    <div className="grid gap-2">
                        <Label htmlFor="security_policy">{t('gatewaysPage.security_policy')}</Label>
                        <Select value={policy || 'Auto'} onValueChange={(v) => onChange('security_policy', v)}>
                            <SelectTrigger id="security_policy"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                {POLICIES.map(p => (
                                    <SelectItem key={p} value={p}>{p === 'Auto' ? t('gatewaysPage.security_policy_auto') : p}</SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    </div>
                )}
            </div>
            {mode && mode !== 'None' && (
                <div className="grid gap-2">
                    <Label htmlFor="server_thumbprint">{t('gatewaysPage.opcua_server_thumbprint')}</Label>
                    <Input
                        id="server_thumbprint"
                        value={serverThumbprint}
                        onChange={(e) => onChange('server_thumbprint', e.target.value)}
                        placeholder={t('gatewaysPage.opcua_server_thumbprint_placeholder')}
                        className="font-mono"
                    />
                </div>
            )}
            {secured && (
                <div className="grid gap-2 rounded-md border bg-muted/50 p-3 text-sm">
                    <div className="flex items-start gap-2">
                        <ShieldCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                        <p className="text-muted-foreground">{t('gatewaysPage.opcua_cert_hint')}</p>
                    </div>
                    {gatewayId ? (
                        <div className="flex flex-wrap items-center gap-2">
                            <Button type="button" variant="outline" size="sm" onClick={showCert} disabled={busy}>
                                {t('gatewaysPage.opcua_cert_show')}
                            </Button>
                            <Button type="button" variant="outline" size="sm" className="gap-1.5" onClick={download}>
                                <Download className="size-4" />{t('gatewaysPage.opcua_cert_download')}
                            </Button>
                        </div>
                    ) : (
                        <p className="text-xs text-muted-foreground">{t('gatewaysPage.opcua_cert_after_save')}</p>
                    )}
                    {cert && (
                        <dl className="grid gap-1 text-xs">
                            <dt className="text-muted-foreground">{t('gatewaysPage.opcua_cert_thumbprint')}</dt>
                            <dd className="break-all font-mono">{cert.thumbprint}</dd>
                            <dt className="text-muted-foreground">{t('gatewaysPage.opcua_cert_uri')}</dt>
                            <dd className="break-all font-mono">{cert.application_uri}</dd>
                            <dt className="pt-1 text-muted-foreground">{t('gatewaysPage.opcua_server_trusted')}</dt>
                            <dd className="break-all font-mono">
                                {cert.server_thumbprint ?? t('gatewaysPage.opcua_server_none')}
                                {cert.server_pinned && <span className="ml-1 font-sans text-muted-foreground">({t('gatewaysPage.opcua_server_pinned')})</span>}
                            </dd>
                            {cert.server_thumbprint && !cert.server_pinned && (
                                <dd>
                                    <Button type="button" variant="outline" size="sm" onClick={resetTrust}>
                                        {t('gatewaysPage.opcua_server_reset')}
                                    </Button>
                                </dd>
                            )}
                        </dl>
                    )}
                </div>
            )}
        </div>
    );
}
