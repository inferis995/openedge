import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { unsApi, type UNSDetails as Data, type UNSNode } from '@/api/uns';
import i18n from '@/i18n';
import { ALARM_TYPE_LABELS } from '@/lib/alarmTypes';
import { showApiError } from '@/lib/api-error-handler';
import { driverLabel } from '@/lib/gatewayDrivers';
import type { StatusTone } from '@/lib/status';
import { useAuthStore } from '@/stores/useAuthStore';
import { AlarmStatusBadge, SeverityBadge } from '@/components/alarms/SeverityBadge';
import { FavoriteStar } from '@/components/mobile/FavoriteStar';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { StatusBadge } from '@/components/ui/status-badge';
import { CopyTopic, TopicText } from './CopyTopic';
import { formatUnsValue, useMeasureValue, useRegisterMeasures } from './live';

const when = (v: string | number) => new Date(v).toLocaleString(i18n.language, { dateStyle: 'short', timeStyle: 'medium' });
const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1).replace(/_/g, ' ');
const alarmType = (type: string) => ALARM_TYPE_LABELS[type.toLowerCase()]?.label ?? sentence(type);

function Part({ title, children }: { title: string; children: ReactNode }) {
    return (
        <section className="space-y-2 border-t px-4 py-4">
            <h3 className="text-sm font-semibold">{title}</h3>
            {children}
        </section>
    );
}

/** A machine or a measure of the namespace: what it is now, its data, its topics, its alarms. */
export function UnsDetails({ orgId, node }: { orgId: number; node: UNSNode }) {
    const { t } = useTranslation();
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['uns-node', orgId, node.path],
        queryFn: () => unsApi.node(node.path),
        refetchInterval: 30_000,
    });
    useRegisterMeasures(data?.value ? [data.value] : undefined);
    const tagId = node.tag_id ?? data?.meta?.tag_id;
    const name = data?.meta?.name ?? data?.machine?.name ?? (node.label || node.name);
    return (
        <>
            <header className="space-y-1 px-4 py-3">
                <div className="flex items-start gap-2">
                    <div className="min-w-0 flex-1">
                        <h2 className="break-words text-lg font-semibold leading-tight">{name === 'calculated' ? t('gatewaysPage.calculated_name') : name}</h2>
                        <p className="text-sm text-muted-foreground">{t(`uns.kind.${node.kind}`)}</p>
                    </div>
                    {node.kind === 'machine' ? <FavoriteStar machinePath={node.path} /> : tagId ? <FavoriteStar tagId={tagId} /> : null}
                </div>
                <div className="flex items-start gap-1">
                    <TopicText topic={node.topic} className="min-w-0 flex-1 pt-1.5 text-xs" />
                    <CopyTopic topic={node.topic} className="max-sm:size-10" />
                </div>
            </header>
            {isLoading && (
                <div className="space-y-2 border-t p-4" aria-busy="true">
                    <span className="sr-only">{t('uns.loading')}</span><Skeleton className="h-8 w-1/3" /><Skeleton className="h-24 w-full" />
                </div>
            )}
            {error && <div className="border-t p-4"><ErrorState title={t('uns.details_failed')} error={error} onRetry={() => void refetch()} /></div>}
            {data?.kind === 'measure' && <Measure data={data} />}
            {data?.kind === 'machine' && <Machine data={data} />}
            {data && <Topics topics={data.topics} />}
            {data && <Alarms data={data} />}
        </>
    );
}

function Measure({ data }: { data: Data }) {
    const { t } = useTranslation();
    const { value, quality, ts } = useMeasureValue(data.value);
    const m = data.meta;
    if (!m) return null;
    const missing = value === undefined || value === null;
    return (
        <>
            <div className="border-t px-4 py-3">
                <div className="flex flex-wrap items-baseline gap-x-2">
                    <span className="text-3xl font-semibold">{formatUnsValue(value)}</span>
                    {m.unit && !missing && <span className="text-base text-muted-foreground">{m.unit}</span>}
                    {quality !== undefined && quality !== 0 && (
                        <StatusBadge tone={quality === 1 ? 'warning' : 'critical'} className="self-center">{t(quality === 1 ? 'uns.quality_uncertain' : 'uns.quality_bad')}</StatusBadge>
                    )}
                </div>
                <p className="text-xs text-muted-foreground">
                    {quality === undefined ? t('uns.no_value') : [quality === 0 && t('uns.quality_good'), ts && t('uns.updated', { when: when(ts) })].filter(Boolean).join('. ')}
                </p>
            </div>
            <Part title={t('uns.meta.section')}>
                <DetailList>
                    {m.description && <DetailItem label={t('uns.meta.description')}>{m.description}</DetailItem>}
                    <DetailItem label={t('uns.meta.protocol')}>{driverLabel(m.protocol)}</DetailItem>
                    <DetailItem label={t('uns.meta.address')}>{m.address && <span className="break-all font-mono text-xs">{m.address}</span>}</DetailItem>
                    <DetailItem label={t('uns.meta.data_type')}>{m.data_type}</DetailItem>
                    {(m.min !== undefined || m.max !== undefined) && (
                        <DetailItem label={t('uns.meta.range')}>{formatUnsValue(m.min)} … {formatUnsValue(m.max)} {m.unit}</DetailItem>
                    )}
                    <DetailItem label={t('uns.meta.limits')}>
                        {(m.limits ?? []).length > 0 && (m.limits ?? []).map((l, i) => (
                            <span key={i} className="block">
                                {alarmType(l.type)}{l.threshold !== undefined && ` ${formatUnsValue(l.threshold)} ${m.unit ?? ''}`}
                                {l.severity && <span className="font-normal text-muted-foreground">, {t(`alarmsPage.severity_${l.severity.toLowerCase()}`, { defaultValue: l.severity })}</span>}
                            </span>
                        ))}
                    </DetailItem>
                    <DetailItem label={t('uns.meta.historized')}>{t(m.historized ? 'uns.yes' : 'uns.no')}</DetailItem>
                    <DetailItem label={t('uns.meta.tag_id')}>{m.tag_id}</DetailItem>
                </DetailList>
            </Part>
        </>
    );
}

const STATES = ['running', 'stopped', 'idle', 'setup', 'fault', 'maintenance'];
const STATE_TONE: Record<string, StatusTone> = {
    running: 'good', stopped: 'neutral', unknown: 'neutral', idle: 'info', setup: 'info', maintenance: 'info', fault: 'critical',
};

function Machine({ data }: { data: Data }) {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const m = data.machine;
    const s = data.state;
    if (!m) return null;
    return (
        <>
            {s && (
                <div className="border-t px-4 py-3">
                    <StatusBadge tone={STATE_TONE[s.state] ?? 'warning'} className="text-base">{t(`uns.state.${s.state}`, { defaultValue: s.state })}</StatusBadge>
                    {s.since && <p className="text-xs text-muted-foreground">{t('uns.since', { when: when(s.since) })}</p>}
                    {s.reason && <p className="mt-1 text-sm">{s.reason}</p>}
                </div>
            )}
            <Part title={t('uns.meta.section')}>
                <DetailList>
                    {m.description && <DetailItem label={t('uns.meta.description')}>{m.description}</DetailItem>}
                    <DetailItem label={t('uns.meta.type')}>{sentence(m.type)}</DetailItem>
                    <DetailItem label={t('uns.meta.points')}>{m.points.length}</DetailItem>
                    {s && <DetailItem label={t('uns.meta.state_from')}>{t(`uns.state_source.${s.source}`, { defaultValue: s.source })}</DetailItem>}
                    {s?.shift && <DetailItem label={t('uns.meta.shift')}>{s.shift.name}</DetailItem>}
                    {m.asset_id ? <DetailItem label={t('uns.meta.asset_id')}>{m.asset_id}</DetailItem> : null}
                    {m.gateway_id ? <DetailItem label={t('uns.meta.gateway_id')}>{m.gateway_id}</DetailItem> : null}
                </DetailList>
            </Part>
            {isAdmin() && !!m.asset_id && s?.source !== 'state_tag' && <SetState assetId={m.asset_id} />}
        </>
    );
}

/** The state of a machine that has no tag for it: one of the usual ones, or a name of the plant's own. */
function SetState({ assetId }: { assetId: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [choice, setChoice] = useState('');
    const [own, setOwn] = useState('');
    const [reason, setReason] = useState('');
    const [busy, setBusy] = useState(false);
    const state = (choice === 'other' ? own : choice).trim();
    const save = async () => {
        setBusy(true);
        try {
            await unsApi.setMachineState(assetId, state, reason.trim());
            toast.success(t('uns.state_saved'));
            setChoice('');
            setOwn('');
            setReason('');
            await qc.invalidateQueries({ queryKey: ['uns-node'] });
        } catch (e) { showApiError(e, t('uns.state_failed')); } finally { setBusy(false); }
    };
    return (
        <Part title={t('uns.set_state')}>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('uns.state_label')} htmlFor="uns-state">
                    <NativeSelect id="uns-state" className="w-full" value={choice} onChange={(e) => setChoice(e.target.value)}>
                        <option value="">{t('uns.choose_state')}</option>
                        {STATES.map((x) => <option key={x} value={x}>{t(`uns.state.${x}`)}</option>)}
                        <option value="other">{t('uns.state_other')}</option>
                    </NativeSelect>
                </Field>
                {choice === 'other' && (
                    <Field label={t('uns.state_name')} htmlFor="uns-state-own">
                        <Input id="uns-state-own" value={own} onChange={(e) => setOwn(e.target.value)} maxLength={32} />
                    </Field>
                )}
                <Field label={t('uns.state_reason')} optional htmlFor="uns-reason" className={choice === 'other' ? 'sm:col-span-2' : undefined}>
                    <Input id="uns-reason" value={reason} onChange={(e) => setReason(e.target.value)} maxLength={200} />
                </Field>
            </div>
            <Button variant="outline" onClick={() => void save()} disabled={busy || state.length < 2}>{t('uns.set_state_do')}</Button>
        </Part>
    );
}

const TOPIC_ORDER = ['value', 'set', 'meta', 'state', 'oee', 'alarm_events', 'events', 'machine', 'area_state'];

function Topics({ topics }: { topics: Record<string, string> }) {
    const { t } = useTranslation();
    const entries = Object.entries(topics).sort(([a], [b]) => (TOPIC_ORDER.indexOf(a) + 1 || 99) - (TOPIC_ORDER.indexOf(b) + 1 || 99));
    return (
        <Part title={t('uns.topics')}>
            <ul className="divide-y">
                {entries.map(([k, v]) => (
                    <li key={k} className="flex items-center gap-2 py-1">
                        <div className="min-w-0 flex-1 gap-3 sm:grid sm:grid-cols-[7rem_minmax(0,1fr)] sm:items-baseline">
                            <span className="block text-sm text-muted-foreground">{t(`uns.topic.${k}`, { defaultValue: k })}</span>
                            <TopicText topic={v} className="block text-xs" />
                        </div>
                        <CopyTopic topic={v} className="max-sm:size-10" />
                    </li>
                ))}
            </ul>
        </Part>
    );
}

function Alarms({ data }: { data: Data }) {
    const { t } = useTranslation();
    return (
        <Part title={t('uns.alarms')}>
            {data.alarms.length === 0 ? <p className="text-sm text-muted-foreground">{t('uns.no_alarms')}</p> : (
                <ul className="divide-y">
                    {data.alarms.map((a) => (
                        <li key={a.id} className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-0.5 py-2 text-sm">
                            <SeverityBadge severity={a.severity} active={a.status !== 'CLEARED'} />
                            <AlarmStatusBadge status={a.status} />
                            <span className="min-w-0">
                                {a.message || a.measure}
                                <span className="block text-xs text-muted-foreground">{a.message ? `${a.measure}, ${alarmType(a.alarm_type)}` : alarmType(a.alarm_type)}</span>
                            </span>
                            <span className="text-right text-xs text-muted-foreground">{when(a.triggered_at)}</span>
                        </li>
                    ))}
                </ul>
            )}
        </Part>
    );
}
