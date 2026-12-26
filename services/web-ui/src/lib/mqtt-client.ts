import type { MqttClient } from 'mqtt';
import { toast } from 'sonner';
import { mqttCredentialsApi } from '@/api/mqttCredentials';
import i18n from '@/i18n';

const OFFLINE_TOAST = 'mqtt-offline';

// A third of the application's code: downloaded beside the first page, not
// before it.
const loadMqtt = async () => (await import('mqtt')).default;

class MQTTClientService {
    private offlineTimer: ReturnType<typeof setTimeout> | null = null;
    private client: MqttClient | null = null;
    private reconnectAttempts = 0;
    private maxReconnectAttempts = 5;
    private reconnectDelay = 5000; // 5 seconds
    private isManuallyDisconnected = false;

    constructor() { }

    /**
     * Opens the connection, signing in first.
     *
     * This used to call mqtt.connect with no username or password. The broker's
     * WebSocket listener allowed anonymous clients to make that work, which on
     * the cloud deployment put the whole broker on the public internet — read
     * every tenant's live values, and publish cmd/write/{gateway}, which the
     * drivers act on. The credentials below are per organization and read-only
     * on the broker; the API only issues them to an authenticated session.
     */
    async connect(): Promise<void> {
        const [creds, mqtt] = await Promise.all([mqttCredentialsApi.get(true), loadMqtt()]);

        return new Promise((resolve, reject) => {
            const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
            // Connect through Nginx proxy (same host/port as the web UI)
            const wsUrl = `${protocol}//${window.location.host}${creds.path}`;

            console.warn('Connecting to MQTT broker:', wsUrl.replace(/\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}/, 'xxx.xxx.xxx.xxx'));

            this.client = mqtt.connect(wsUrl, {
                clientId: `web-ui-${Date.now()}`,
                username: creds.username,
                password: creds.password,
                clean: true,
                connectTimeout: 10000,
                reconnectPeriod: this.reconnectDelay,
                keepalive: 60,
            });

            this.client.on('connect', () => {
                console.warn('MQTT connected successfully');
                // Back: the warning goes, and a pending one is never shown.
                if (this.offlineTimer) { clearTimeout(this.offlineTimer); this.offlineTimer = null; }
                toast.dismiss(OFFLINE_TOAST);
                this.reconnectAttempts = 0;
                this.isManuallyDisconnected = false;
                resolve();
            });

            this.client.on('message', (_topic: string, _payload: Buffer) => {
                // Potential future generic message handling
            });

            this.client.on('error', (err) => {
                console.error('MQTT error:', err);
                this.reconnectAttempts++;
                if (this.reconnectAttempts >= this.maxReconnectAttempts) {
                    toast.error(i18n.t('nav.mqtt_failed'), { id: OFFLINE_TOAST });
                    reject(err);
                }
            });

            this.client.on('offline', () => {
                console.warn('MQTT client offline');
                // Only a drop that lasts: a reconnect within seconds (a phone
                // waking up, a proxy recycling the socket) is not news, and the
                // header already shows the connection state. One toast, never
                // a stack of them.
                if (!this.isManuallyDisconnected && !this.offlineTimer) {
                    this.offlineTimer = setTimeout(() => {
                        this.offlineTimer = null;
                        if (!this.client?.connected) toast.warning(i18n.t('nav.mqtt_reconnecting'), { id: OFFLINE_TOAST });
                    }, 10_000);
                }
            });

            this.client.on('reconnect', () => {
                console.warn('MQTT reconnecting...');
            });
        });
    }

    disconnect(): void {
        this.isManuallyDisconnected = true;
        if (this.client) {
            this.client.end();
            this.client = null;
        }
    }

    isConnected(): boolean {
        return this.client?.connected || false;
    }
}

/**
 * The one way anything in this app opens an MQTT connection.
 *
 * There were three: this service, useSparkplugListener and MqttMonitorPage, each
 * with its own copy of the URL and its own mqtt.connect — and all three
 * connected anonymously. A rule written in three places is a rule that will be
 * missed in the fourth, and the missed one here means an unauthenticated socket
 * to the broker. Signing in happens once, here.
 */
// The organization's Unified Namespace filter, known once connected.
let unsFilter = '';

/** The filter of the signed-in organization's Unified Namespace (uns/{org}/#). */
export function currentUnsFilter(): string {
    return unsFilter;
}

export async function connectAuthenticatedMqtt(
    clientIdPrefix: string,
    options: { reconnectPeriod?: number } = {},
): Promise<MqttClient> {
    const [creds, mqtt] = await Promise.all([mqttCredentialsApi.get(), loadMqtt()]);
    unsFilter = creds.uns_filter || '';
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const wsUrl = `${protocol}//${window.location.host}${creds.path}`;

    return mqtt.connect(wsUrl, {
        clientId: `${clientIdPrefix}-${Date.now()}`,
        username: creds.username,
        password: creds.password,
        clean: true,
        connectTimeout: 10000,
        reconnectPeriod: options.reconnectPeriod ?? 5000,
        keepalive: 60,
    });
}

// Singleton instance
let mqttClientInstance: MQTTClientService | null = null;

export const getMQTTClient = (): MQTTClientService => {
    if (!mqttClientInstance) {
        mqttClientInstance = new MQTTClientService();
    }
    return mqttClientInstance;
};

export default MQTTClientService;
