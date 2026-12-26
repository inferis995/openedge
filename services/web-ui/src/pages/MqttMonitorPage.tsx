import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { type MqttClient } from 'mqtt';
import { useTranslation } from 'react-i18next';

import { Pause, Play, Radio } from '@/components/icons';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';
import { InfoTip } from '@/components/verticals/kit';
import i18n from '@/i18n';
import { connectAuthenticatedMqtt, currentUnsFilter } from '@/lib/mqtt-client';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { convertSparkplugQuality, decodeSparkplugB, isProtobufData } from '@/utils/sparkplugDecoder';

type MessageFormat = 'all' | 'legacy' | 'sparkplug';

interface MqttMessage {
    id: string;
    topic: string;
    tagId: number;
    tagAlias: string;
    value: number | boolean | string;
    timestamp: number;
    quality: number;
    receivedAt: Date;
    format: 'legacy' | 'sparkplug';
}

const MAX_MESSAGES = 200;
const BATCH_INTERVAL = 100; // Batch updates every 100ms

const QUALITY = [
    { tone: 'good', label: 'mqttMonitor.q_good' },
    { tone: 'warning', label: 'mqttMonitor.q_uncertain' },
    { tone: 'critical', label: 'mqttMonitor.q_bad' },
] as const;
const qualityOf = (q: number) => QUALITY[q === 0 ? 0 : q === 1 ? 1 : 2];

/** The value as it travels: a point for the decimals, true and false. */
const formatValue = (value: number | boolean | string) =>
    typeof value === 'number' && !Number.isInteger(value) ? String(Number(value.toFixed(4))) : String(value);

const formatTime = (date: Date) => {
    const time = date.toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit', second: '2-digit' });
    return `${time}.${String(date.getMilliseconds()).padStart(3, '0')}`;
};
/** A value kept by the broker can be days old: then the hour alone would lie. */
const formatStamp = (date: Date) => (date.toDateString() === new Date().toDateString()
    ? formatTime(date)
    : date.toLocaleString(i18n.language, { day: '2-digit', month: '2-digit', year: '2-digit', hour: '2-digit', minute: '2-digit' }));

/** "[DBIRTH] press-1": a Sparkplug node or device that comes or goes, not a value. */
const LIFECYCLE = /^\[([DN])(BIRTH|DEATH)\] ?/;

const matches = (m: MqttMessage, format: MessageFormat, text: string) => {
    if (format !== 'all' && m.format !== format) return false;
    const q = text.trim().toLowerCase();
    return !q || m.topic.toLowerCase().includes(q) || m.tagAlias.toLowerCase().includes(q) || (m.tagId > 0 && String(m.tagId).includes(q));
};

// Two lines on a phone (the topic, then time, quality and value), one from sm upwards.
const ROW = 'grid grid-cols-[auto_minmax(0,1fr)_auto] items-baseline gap-x-3 px-4 sm:grid-cols-[6.5rem_3rem_minmax(0,1fr)_minmax(5rem,auto)_6rem]';

const MessageRow = ({ msg, time }: { msg: MqttMessage; time: string }) => {
    const { t } = useTranslation();
    const life = msg.format === 'sparkplug' ? LIFECYCLE.exec(msg.tagAlias) : null;
    const death = life?.[2] === 'DEATH';
    const alias = life || (msg.tagAlias && msg.tagAlias !== msg.topic.split('/').pop()) ? msg.tagAlias : null;
    const quality = qualityOf(msg.quality);
    return (
        <div role="row" className={cn(ROW, 'border-b py-2 text-xs last:border-b-0 sm:py-1.5', death && 'bg-status-critical/8')}>
            <span role="cell" className="order-2 tabular-nums text-muted-foreground sm:order-none">{time}</span>
            <span role="cell" className="hidden tabular-nums text-muted-foreground sm:block">{msg.tagId > 0 ? msg.tagId : '–'}</span>
            <span role="cell" className="order-1 col-span-3 min-w-0 break-words font-mono sm:order-none sm:col-span-1">
                {alias && <span className={cn('mr-2 font-semibold', death && 'text-status-critical')}>{alias}</span>}
                <span className={alias ? 'text-muted-foreground' : undefined}>
                    {msg.topic.split('/').map((part, i) => <Fragment key={i}>{i > 0 && <>/<wbr /></>}{part}</Fragment>)}
                </span>
            </span>
            <span role="cell" className="order-4 max-w-56 break-all text-right font-mono font-semibold sm:order-none">{formatValue(msg.value)}</span>
            <span role="cell" className="order-3 sm:order-none">
                <StatusBadge tone={quality.tone} className={quality.tone === 'good' ? 'max-sm:hidden' : undefined}>{t(quality.label)}</StatusBadge>
            </span>
        </div>
    );
};

const Monitor = () => {
    const { t } = useTranslation();
    const [messages, setMessages] = useState<MqttMessage[]>([]);
    // 'opening' until the broker answers the first time.
    const [link, setLink] = useState<'opening' | 'open' | 'down'>('opening');
    const [isPaused, setIsPaused] = useState(false);
    const [filter, setFilter] = useState('');
    const [formatFilter, setFormatFilter] = useState<MessageFormat>('all');
    const [view, setView] = useState<'live' | 'last'>('live');
    // The last message of each topic. The broker sends the ones it keeps on
    // subscribing, so this fills up without any live traffic.
    const [lastByTopic, setLastByTopic] = useState<Map<string, MqttMessage>>(new Map());
    const [autoScroll, setAutoScroll] = useState(true);
    const [stats, setStats] = useState({ total: 0, legacy: 0, sparkplug: 0 });

    const clientRef = useRef<MqttClient | null>(null);
    const listRef = useRef<HTMLDivElement>(null);
    const isPausedRef = useRef(false);
    const isMountedRef = useRef(true);
    const pendingMessagesRef = useRef<MqttMessage[]>([]);
    const batchTimeoutRef = useRef<NodeJS.Timeout | null>(null);

    // Keep ref in sync with state
    useEffect(() => {
        isPausedRef.current = isPaused;
    }, [isPaused]);

    // Batch update function - processes pending messages in batches
    const flushPendingMessages = useCallback(() => {
        if (!isMountedRef.current) return;

        const pending = pendingMessagesRef.current;
        if (pending.length === 0) return;

        pendingMessagesRef.current = [];

        setMessages(prev => {
            const newMessages = [...prev, ...pending];
            if (newMessages.length > MAX_MESSAGES) {
                return newMessages.slice(-MAX_MESSAGES);
            }
            return newMessages;
        });
    }, []);

    // Schedule batch update
    const scheduleBatch = useCallback(() => {
        if (batchTimeoutRef.current) return;

        batchTimeoutRef.current = setTimeout(() => {
            batchTimeoutRef.current = null;
            flushPendingMessages();
        }, BATCH_INTERVAL);
    }, [flushPendingMessages]);

    // Add message to pending batch
    const addMessage = useCallback((msg: MqttMessage, format: 'legacy' | 'sparkplug') => {
        if (!isMountedRef.current) return;

        setStats(prev => ({
            total: prev.total + 1,
            legacy: prev.legacy + (format === 'legacy' ? 1 : 0),
            sparkplug: prev.sparkplug + (format === 'sparkplug' ? 1 : 0)
        }));

        setLastByTopic(prev => {
            const next = new Map(prev);
            next.set(msg.topic, msg);
            return next;
        });

        if (isPausedRef.current) return;

        pendingMessagesRef.current.push(msg);
        scheduleBatch();
    }, [scheduleBatch]);

    // Extract alias from topic path
    const extractAliasFromTopic = (topic: string): string => {
        const parts = topic.split('/');
        return parts[parts.length - 1] || topic;
    };

    // Connect to MQTT broker directly
    useEffect(() => {
        isMountedRef.current = true;

        console.warn('[MQTT Monitor] Connecting...');

        // The broker requires credentials, and fetching them is a round trip to
        // the API, so the client arrives asynchronously — see wire() below.
        // `disposed` guards the unmount-while-connecting case: without it the
        // socket would open after cleanup and never be closed.
        let disposed = false;

        // Registered once the signed-in client exists.
        const wire = (client: MqttClient) => {
            client.on('connect', () => {
                if (!isMountedRef.current) return;
                setLink('open');
                console.warn('[MQTT Monitor] Connected to MQTT broker');

                // The organization's Unified Namespace: uns/{org}/#
                const filter = currentUnsFilter();
                if (filter) {
                    client.subscribe(filter, { qos: 0 }, (err) => {
                        if (err) {
                            console.error(`[MQTT Monitor] Subscribe error (${filter}):`, err);
                        } else {
                            console.warn(`[MQTT Monitor] Subscribed to ${filter} (UNS)`);
                        }
                    });
                }

                // Subscribe to Sparkplug B topics
                client.subscribe('spBv1.0/#', { qos: 0 }, (err) => {
                    if (err) {
                        console.error('[MQTT Monitor] Subscribe error (spBv1.0/#):', err);
                    } else {
                        console.warn('[MQTT Monitor] Subscribed to spBv1.0/# (Sparkplug B)');
                    }
                });
            });

            client.on('message', (topic: string, payload: Buffer) => {
                if (!isMountedRef.current) return;

                try {
                    // Determine format based on topic
                    const isSparkplug = topic.startsWith('spBv1.0/');

                    if (isSparkplug) {
                        // Try to decode as Protobuf first
                        if (isProtobufData(payload)) {
                            const decoded = decodeSparkplugB(payload);
                            if (decoded && decoded.metrics.length > 0) {
                                const topicParts = topic.split('/');
                                const msgType = topicParts[2] || '';
                                const nodeId = topicParts[3] || '';
                                const deviceId = topicParts[4] || '';

                                // Only show ONE message per payload (not one per metric)
                                let tagAlias: string;
                                let value: number | boolean | string;
                                let quality: number;

                                if (msgType === 'DBIRTH' || msgType === 'NBIRTH') {
                                    tagAlias = `[${msgType}] ${deviceId || nodeId}`;
                                    value = i18n.t('mqttMonitor.metrics', { count: decoded.metrics.length });
                                    quality = 0;
                                } else if (msgType === 'DDEATH' || msgType === 'NDEATH') {
                                    tagAlias = `[${msgType}] ${deviceId || nodeId}`;
                                    value = i18n.t('mqttMonitor.offline');
                                    quality = 2;
                                } else {
                                    // DDATA / NDATA — just show first metric as sample
                                    const metric = decoded.metrics[0];
                                    tagAlias = metric.name || deviceId || extractAliasFromTopic(topic);
                                    value = metric.value ?? '-';
                                    quality = convertSparkplugQuality(metric.quality);
                                }

                                const msg: MqttMessage = {
                                    id: `${Date.now()}-${Math.random().toString(36).substr(2, 9)}`,
                                    topic: topic,
                                    tagId: 0,
                                    tagAlias,
                                    value,
                                    timestamp: decoded.timestamp || Date.now(),
                                    quality,
                                    receivedAt: new Date(),
                                    format: 'sparkplug'
                                };

                                addMessage(msg, 'sparkplug');
                                return;
                            }
                        }

                        // Fallback: try JSON parse
                        try {
                            const data = JSON.parse(payload.toString());
                            const topicParts = topic.split('/');
                            const msgType = topicParts[2] || '';
                            const nodeId = topicParts[3] || '';
                            const deviceId = topicParts[4] || '';
                            const metrics = data.Metrics || data.metrics || [];
                            const metricCount = Array.isArray(metrics) ? metrics.length : 1;

                            let tagAlias: string;
                            let value: number | boolean | string;
                            let quality: number;

                            if (msgType === 'DBIRTH' || msgType === 'NBIRTH') {
                                tagAlias = `[${msgType}] ${deviceId || nodeId}`;
                                value = i18n.t('mqttMonitor.metrics', { count: metricCount });
                                quality = 0;
                            } else if (msgType === 'DDEATH' || msgType === 'NDEATH') {
                                tagAlias = `[${msgType}] ${deviceId || nodeId}`;
                                value = i18n.t('mqttMonitor.offline');
                                quality = 2;
                            } else {
                                const metric = Array.isArray(metrics) ? metrics[0] : metrics;
                                const sparkplugQuality = metric?.Quality ?? metric?.quality ?? 192;
                                tagAlias = metric?.Name || metric?.name || extractAliasFromTopic(topic);
                                value = metric?.Value ?? metric?.value ?? '-';
                                quality = convertSparkplugQuality(sparkplugQuality);
                            }

                            const msg: MqttMessage = {
                                id: `${Date.now()}-${Math.random().toString(36).substr(2, 9)}`,
                                topic: topic,
                                tagId: 0,
                                tagAlias,
                                value,
                                timestamp: data.Timestamp || data.timestamp || Date.now(),
                                quality,
                                receivedAt: new Date(),
                                format: 'sparkplug'
                            };

                            addMessage(msg, 'sparkplug');
                            return;
                        } catch {
                            // Not JSON, show as binary
                            const msg: MqttMessage = {
                                id: `${Date.now()}-${Math.random().toString(36).substr(2, 9)}`,
                                topic: topic,
                                tagId: 0,
                                tagAlias: `[BINARY] ${extractAliasFromTopic(topic)}`,
                                value: i18n.t('mqttMonitor.bytes', { count: payload.length }),
                                timestamp: Date.now(),
                                quality: 0,
                                receivedAt: new Date(),
                                format: 'sparkplug'
                            };

                            addMessage(msg, 'sparkplug');
                            return;
                        }
                    }

                    // Unified Namespace (JSON). Metadata, events and an empty
                    // retained message (a topic cleared) are not values.
                    const leaf = topic.split('/').pop() || '';
                    if (payload.length === 0 || leaf.startsWith('_') || topic.includes('/_events/')) return;
                    const message = payload.toString();
                    let data: { tag_id?: number; v?: unknown; value?: unknown; ts?: number; timestamp?: number; q?: number; quality?: number };

                    try {
                        data = JSON.parse(message);
                    } catch {
                        data = { v: message, ts: Date.now(), q: 0 };
                    }

                    const msg: MqttMessage = {
                        id: `${Date.now()}-${Math.random().toString(36).substr(2, 9)}`,
                        topic: topic,
                        tagId: data.tag_id || 0,
                        tagAlias: extractAliasFromTopic(topic),
                        value: (typeof data.v === 'string' || typeof data.v === 'number' || typeof data.v === 'boolean')
                            ? data.v
                            : (typeof data.value === 'string' || typeof data.value === 'number' || typeof data.value === 'boolean')
                                ? data.value : '-',
                        timestamp: data.ts || data.timestamp || Date.now(),
                        quality: data.q ?? data.quality ?? 0,
                        receivedAt: new Date(),
                        format: 'legacy'
                    };

                    addMessage(msg, 'legacy');
                } catch (e) {
                    console.error('[MQTT Monitor] Parse error:', e);
                }
            });

            client.on('error', (err) => {
                console.error('[MQTT Monitor] Error:', err);
            });

            client.on('close', () => {
                if (!isMountedRef.current) return;
                setLink('down');
                console.warn('[MQTT Monitor] Disconnected');
            });

            client.on('reconnect', () => {
                console.warn('[MQTT Monitor] Reconnecting...');
            });

        };

        connectAuthenticatedMqtt('mqtt-monitor', { reconnectPeriod: 3000 })
            .then((client) => {
                if (disposed) {
                    client.end(true);
                    return;
                }
                clientRef.current = client;
                wire(client);
            })
            .catch((err) => {
                console.error('[MQTT Monitor] no MQTT credentials, not connecting:', err);
                if (!disposed) setLink('down');
            });

        return () => {
            console.warn('[MQTT Monitor] Cleanup - closing connection');
            isMountedRef.current = false;

            // Clear any pending batch timeout
            if (batchTimeoutRef.current) {
                clearTimeout(batchTimeoutRef.current);
                batchTimeoutRef.current = null;
            }

            // Force flush any remaining messages
            pendingMessagesRef.current = [];

            // End MQTT connection immediately (not gracefully to avoid blocking).
            // Via the ref, because the client is now created asynchronously and
            // may not exist yet — `disposed` above stops one that is still on
            // its way from outliving this effect.
            disposed = true;
            if (clientRef.current) {
                clientRef.current.removeAllListeners();
                clientRef.current.end(true); // Force close immediately
                clientRef.current = null;
            }
        };
    }, [addMessage]);

    // Follow the newest: scroll the list, never the page.
    useEffect(() => {
        const list = listRef.current;
        if (autoScroll && view === 'live' && list) list.scrollTop = list.scrollHeight;
    }, [messages, autoScroll, view]);

    // Resume: add paused messages
    const handleResume = useCallback(() => {
        setIsPaused(false);
        // Clear any pending since we were paused
        pendingMessagesRef.current = [];
    }, []);

    const handleClear = () => {
        setMessages([]);
        pendingMessagesRef.current = [];
        setLastByTopic(new Map());
        setStats({ total: 0, legacy: 0, sparkplug: 0 });
    };

    const live = view === 'live';
    const shown = useMemo(() => {
        const all = live ? messages : [...lastByTopic.values()].sort((a, b) => a.topic.localeCompare(b.topic));
        return all.filter((m) => matches(m, formatFilter, filter));
    }, [live, messages, lastByTopic, formatFilter, filter]);
    const total = live ? messages.length : lastByTopic.size;
    const n = (v: number) => v.toLocaleString(i18n.language);

    const emptyTitle = total > 0 ? 'mqttMonitor.no_match'
        : link === 'down' ? 'mqttMonitor.not_connected'
            : live && isPaused ? 'mqttMonitor.paused' : 'mqttMonitor.waiting';
    const emptyText = total > 0 ? undefined : link === 'down' ? t('mqttMonitor.not_connected_desc') : t('mqttMonitor.waiting_desc');

    return (
        <div className="space-y-4">
            <SettingsPageHeader
                icon={Radio}
                title={t('mqttMonitor.title')}
                description={t('mqttMonitor.subtitle')}
                actions={
                    <StatusBadge tone={link === 'open' ? 'good' : link === 'down' ? 'critical' : 'neutral'}>
                        {t(link === 'open' ? 'mqttMonitor.connected' : link === 'down' ? 'mqttMonitor.disconnected' : 'mqttMonitor.connecting')}
                    </StatusBadge>
                }
            />

            <Toolbar>
                <Segmented value={view} onValueChange={setView} label={t('mqttMonitor.view')} options={[
                    { value: 'live', label: t('mqttMonitor.view_live') },
                    { value: 'last', label: t('mqttMonitor.view_last') },
                ]} />
                <SearchInput value={filter} onValueChange={setFilter} placeholder={t('mqttMonitor.filter_ph')} className="sm:w-auto sm:min-w-56 sm:flex-1" />
                <NativeSelect value={formatFilter} onChange={(e) => setFormatFilter(e.target.value as MessageFormat)} aria-label={t('mqttMonitor.col_format')} className="max-sm:w-full sm:w-44">
                    <option value="all">{t('mqttMonitor.all')}</option>
                    <option value="legacy">Unified Namespace</option>
                    <option value="sparkplug">Sparkplug B</option>
                </NativeSelect>
            </Toolbar>

            <section className="overflow-hidden rounded-lg border bg-card">
                <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b px-4 py-2">
                    <p className="flex items-center gap-1 text-sm text-muted-foreground">
                        {live
                            ? t('mqttMonitor.counts', { count: stats.total, total: n(stats.total), uns: n(stats.legacy), sparkplug: n(stats.sparkplug) })
                            : t('mqttMonitor.topics', { count: lastByTopic.size })}
                        {(filter.trim() || formatFilter !== 'all') && <>. {t('mqttMonitor.shown', { shown: n(shown.length), total: n(total) })}</>}
                        <InfoTip label={t('mqttMonitor.about')}>{live ? t('mqttMonitor.stream_desc', { max: MAX_MESSAGES }) : t('mqttMonitor.last_desc')}</InfoTip>
                    </p>
                    <div className="flex flex-wrap items-center gap-2">
                        <Button variant="ghost" size="sm" onClick={handleClear}>{t('mqttMonitor.clear')}</Button>
                        {live && (
                            <>
                                <FilterChip pressed={autoScroll} onPressedChange={setAutoScroll} className="h-8">{t('mqttMonitor.autoscroll')}</FilterChip>
                                {isPaused ? (
                                    <Button size="sm" onClick={handleResume}><Play size={16} aria-hidden />{t('mqttMonitor.resume')}</Button>
                                ) : (
                                    <Button size="sm" variant="outline" onClick={() => setIsPaused(true)}><Pause size={16} aria-hidden />{t('mqttMonitor.pause')}</Button>
                                )}
                            </>
                        )}
                    </div>
                </div>

                {shown.length === 0 ? (
                    <EmptyState icon={Radio} title={t(emptyTitle)} description={emptyText} className="min-h-64" />
                ) : (
                    <div key={view} ref={listRef} role="table" aria-label={t(live ? 'mqttMonitor.view_live' : 'mqttMonitor.view_last')} tabIndex={0}
                        className="h-[60dvh] overflow-y-auto sm:h-[calc(100dvh-21rem)] sm:min-h-80">
                        <div role="rowgroup" className="sticky top-0 z-10 border-b bg-card max-sm:hidden">
                            <div role="row" className={cn(ROW, 'py-1.5 text-xs font-medium text-muted-foreground')}>
                                <span role="columnheader">{t('mqttMonitor.col_time')}</span>
                                <span role="columnheader">{t('mqttMonitor.col_tag_id')}</span>
                                <span role="columnheader">{t('mqttMonitor.col_topic')}</span>
                                <span role="columnheader" className="text-right">{t('mqttMonitor.col_value')}</span>
                                <span role="columnheader">{t('mqttMonitor.col_quality')}</span>
                            </div>
                        </div>
                        <div role="rowgroup">
                            {shown.map((m) => (
                                <MessageRow key={live ? m.id : m.topic} msg={m} time={live ? formatTime(m.receivedAt) : formatStamp(new Date(m.timestamp))} />
                            ))}
                        </div>
                    </div>
                )}
            </section>
        </div>
    );
};

/** The credentials belong to one organization: another one picked in the header is another connection. */
const MqttMonitorPage = () => {
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    return <Monitor key={orgId ?? 'none'} />;
};

export default MqttMonitorPage;
