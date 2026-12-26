import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, Loader2, PlugZap, XCircle } from '@/components/icons';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { testMqttBroker, type MqttProbeResult } from '@/api/system';
import { showApiError } from '@/lib/api-error-handler';

interface Props {
    target: 'cloud' | 'external';
    host: string;
    port: number;
    username?: string;
    password?: string;
}

/**
 * "Test connection" for a broker, before saving it.
 *
 * The only way to know whether a cloud broker's settings were right used to be
 * to save them and read the historian's log. This connects the way the
 * platform will and says what went wrong in words: wrong host, port closed,
 * TLS, password.
 */
export default function MqttProbeButton({ target, host, port, username, password }: Props) {
    const { t } = useTranslation();
    const [busy, setBusy] = useState(false);
    const [result, setResult] = useState<MqttProbeResult | null>(null);

    const run = async () => {
        setBusy(true);
        setResult(null);
        try {
            setResult(await testMqttBroker({ target, host: host.trim(), port, username, password }));
        } catch (e) {
            showApiError(e);
        } finally {
            setBusy(false);
        }
    };

    return (
        <div className="space-y-3">
            <Button type="button" variant="outline" size="sm" onClick={() => void run()} disabled={busy || !host.trim()}>
                {busy ? <Loader2 className="size-4 animate-spin" /> : <PlugZap className="size-4" />}
                {t('mqttSettings.test')}
            </Button>
            {result && (
                <Alert variant={result.ok ? 'success' : 'destructive'}>
                    {result.ok ? <CheckCircle2 aria-hidden /> : <XCircle aria-hidden />}
                    <AlertTitle>
                        {result.ok
                            ? t('mqttSettings.ok', { ms: result.latency_ms, transport: result.scheme === 'ssl' ? 'TLS' : 'TCP' })
                            : t(`mqttSettings.fail_${result.code ?? 'error'}`, { host, port, defaultValue: t('mqttSettings.fail_error') })}
                    </AlertTitle>
                    {!result.ok && result.message && <AlertDescription className="break-all font-mono text-xs text-muted-foreground">{result.message}</AlertDescription>}
                    {!result.ok && result.code === 'tls' && port !== 8883 && <AlertDescription>{t('mqttSettings.tls_hint')}</AlertDescription>}
                </Alert>
            )}
        </div>
    );
}
