import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Download } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { confirmAction } from '@/lib/confirm';
import { gatewaysApi, type OpcUaClientCertificate } from '@/api/gateways';
import { showApiError } from '@/lib/api-error-handler';

/** The client certificate the OPC UA server must trust when the connection is secured, and the server's that the gateway trusts. */
export function OpcUaCertificate({ gatewayId }: { gatewayId?: number }) {
    const { t } = useTranslation();
    const [cert, setCert] = useState<OpcUaClientCertificate | null>(null);
    const [busy, setBusy] = useState(false);

    const attempt = async (fn: (id: number) => Promise<void>) => {
        if (!gatewayId) return;
        setBusy(true);
        try {
            await fn(gatewayId);
        } catch (e) {
            showApiError(e, t('gatewaysPage.opcua_cert_failed'));
        } finally {
            setBusy(false);
        }
    };
    const show = () => attempt(async (id) => setCert(await gatewaysApi.opcuaCertificate(id)));
    const resetTrust = () => attempt(async (id) => {
        if (!(await confirmAction({ title: t('gatewaysPage.opcua_server_reset'), description: t('gatewaysPage.opcua_server_reset_confirm') }))) return;
        await gatewaysApi.resetOpcuaServerTrust(id);
        setCert(await gatewaysApi.opcuaCertificate(id));
    });
    const download = () => attempt(async (id) => {
        const url = URL.createObjectURL(await gatewaysApi.opcuaCertificateDer(id));
        const a = document.createElement('a');
        a.href = url;
        a.download = `openedge-gateway-${id}.der`;
        a.click();
        URL.revokeObjectURL(url);
    });

    return (
        <div className="space-y-3 border-t pt-3">
            <div>
                <p className="text-sm font-medium">{t('gatewaysPage.opcua_cert_title')}</p>
                <p className="mt-0.5 text-xs text-muted-foreground">
                    {t('gatewaysPage.opcua_cert_hint')}{!gatewayId && ` ${t('gatewaysPage.opcua_cert_after_save')}`}
                </p>
            </div>
            {gatewayId && (
                <div className="flex flex-wrap items-center gap-2">
                    <Button type="button" variant="outline" size="sm" onClick={() => void download()} disabled={busy}>
                        <Download size={16} aria-hidden />{t('gatewaysPage.opcua_cert_download')}
                    </Button>
                    {!cert && <Button type="button" variant="ghost" size="sm" onClick={() => void show()} disabled={busy}>{t('gatewaysPage.opcua_cert_show')}</Button>}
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
                        <Button type="button" variant="outline" size="sm" onClick={() => void resetTrust()} disabled={busy}>{t('gatewaysPage.opcua_server_reset')}</Button>
                    )}
                </>
            )}
        </div>
    );
}
