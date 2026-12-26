// One finding of the network monitor (docs/modules/OT_IDS.md): what happened,
// between which devices, what to do about it, and the buttons that settle it.
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronRight } from '@/components/icons';
import { idsApi, type Detection, type DetectionAction } from '@/api/otIdsRisk';
import { Button } from '@/components/ui/button';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Field } from '@/components/ui/field';
import { PriorityLabel } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fmtWhen } from '@/lib/mesFormat';
import { detectionParams, protocolLabel } from '@/lib/otIdsRisk';
import { severityPriority } from '@/lib/status';

export function DetectionStatusLabel({ status }: { status: Detection['status'] }) {
    const { t } = useTranslation();
    const word = t(`otids.status.${status}`);
    // Waiting for a person: the only state that asks for a colour.
    if (status === 'open') return <StatusBadge tone="info">{word}</StatusBadge>;
    return <span className={status === 'acknowledged' ? undefined : 'text-muted-foreground'}>{word}</span>;
}

/** One end of the traffic: its name when the inventory knows it, its address, its zone. */
function Host({ ip, name, assetId, zone }: { ip: string; name: string; assetId: number | null; zone: string }) {
    const known = !!name && name !== ip;
    return (
        <>
            {assetId ? <Link className="text-primary hover:underline" to={`/ot/assets/${assetId}`}>{known ? name : ip}</Link>
                : known ? name : <span className="font-mono text-xs">{ip}</span>}
            {known && <span className="block font-mono text-xs font-normal text-muted-foreground">{ip}</span>}
            {zone && <span className="block text-xs font-normal text-muted-foreground">{zone}</span>}
        </>
    );
}

export function DetectionDetail({ org, d, writer, incidents, onDone }: {
    org: number; d: Detection; writer: boolean; incidents: boolean; onDone: () => void;
}) {
    const { t } = useTranslation();
    const [note, setNote] = useState(d.note);
    const act = useMutation({
        mutationFn: (a: DetectionAction) => idsApi.act(org, d.id, a, note),
        onSuccess: (_r, a) => { onDone(); showApiSuccess(t(`otids.did.${a}`)); },
        onError: (e) => showApiError(e, t('otids.act_failed')),
    });
    const incident = useMutation({
        mutationFn: () => idsApi.incident(org, d.id),
        onSuccess: () => { onDone(); showApiSuccess(t('otids.incident_opened')); }, onError: (e) => showApiError(e, t('otids.act_failed')),
    });
    const ev = d.evidence ?? {};
    const active = d.status === 'open' || d.status === 'acknowledged';
    const ops = Array.isArray(ev.ops) ? (ev.ops as { code: string; name: string; category: string; count: number }[]) : [];
    const busy = act.isPending || incident.isPending;
    const small = 'block text-xs font-normal text-muted-foreground';
    return (
        <article className="text-sm" aria-label={t(`otids.kind.${d.kind}`)}>
            <div className="space-y-2 p-4">
                <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                    <PriorityLabel level={severityPriority(d.severity)} active={active}>{t(`otids.sev.${d.severity}`)}</PriorityLabel>
                    <DetectionStatusLabel status={d.status} />
                </div>
                <h2 className="text-lg font-semibold leading-snug">{t(`otids.kind.${d.kind}`)}</h2>
                <p className="break-words">{t(`otids.det.${d.kind}`, detectionParams(d))}</p>
            </div>
            <div className="space-y-3 border-t p-4">
                <h3 className="font-semibold">{t('otids.what_to_do')}</h3>
                <p>{t(`otids.todo.${d.kind}`, { defaultValue: '' })}{d.kind === 'cross_zone' && <> <Link className="font-medium text-primary hover:underline" to="/ot/zones">{t('otids.to_zones')}</Link></>}</p>
                {writer && (
                    <>
                        <Field label={t('otids.note')} htmlFor={`det-note-${d.id}`} optional hint={t('otids.note_hint')}>
                            <Textarea id={`det-note-${d.id}`} value={note} onChange={(e) => setNote(e.target.value)} rows={2} />
                        </Field>
                        <div className="flex flex-wrap items-center gap-2">
                            {d.status === 'open' && <Button disabled={busy} onClick={() => act.mutate('acknowledge')}>{t('otids.act.acknowledge')}</Button>}
                            {active && d.kind !== 'sensor_offline' && <Button variant="outline" disabled={busy} title={t('otids.act.whitelist_help')} onClick={() => act.mutate('whitelist')}>{t('otids.act.whitelist')}</Button>}
                            {active && <Button variant={d.status === 'open' ? 'outline' : 'default'} disabled={busy} onClick={() => act.mutate('close')}>{t('otids.act.close')}</Button>}
                            {!active && <Button variant="outline" disabled={busy} onClick={() => act.mutate('reopen')}>{t('otids.act.reopen')}</Button>}
                            {incidents && !d.incident_id && <Button variant="ghost" disabled={busy} onClick={() => incident.mutate()}>{t('otids.open_incident')}</Button>}
                        </div>
                    </>
                )}
            </div>
            <DetailList className="border-t px-4 py-2">
                {(d.src_ip || d.src_asset_name) && <DetailItem label={t(d.dst_ip ? 'otids.col.from' : 'otids.col.device')}><Host ip={d.src_ip} name={d.src_asset_name} assetId={d.src_asset_id} zone={d.src_zone_name} /></DetailItem>}
                {d.dst_ip && <DetailItem label={t('otids.col.to')}><Host ip={d.dst_ip} name={d.dst_asset_name} assetId={d.dst_asset_id} zone={d.dst_zone_name} /></DetailItem>}
                {d.protocol && <DetailItem label={t('otids.col.protocol')}>{protocolLabel(d.protocol) || '–'}{d.port > 0 && <span className={small}>{t('otids.port', { port: d.port, transport: d.transport.toUpperCase() })}</span>}</DetailItem>}
                {ops.length > 0 && (
                    <DetailItem label={t('otids.functions')}>
                        {ops.map((o) => (
                            <span key={o.code} className="block">{o.name}
                                <span className="font-normal text-muted-foreground"> {t(`otids.cat.${o.category}`, { defaultValue: o.category })}, {t('otids.times', { count: o.count })}</span></span>
                        ))}
                    </DetailItem>
                )}
                {d.occurrences > 1 && <DetailItem label={t('otids.first_time')}>{fmtWhen(d.first_seen)}</DetailItem>}
                <DetailItem label={t(d.occurrences > 1 ? 'otids.last_time' : 'otids.col.when')}>{fmtWhen(d.last_seen)}{d.occurrences > 1 && <span className={small}>{t('otids.seen_times', { count: d.occurrences })}</span>}</DetailItem>
                <DetailItem label={t('otids.col.sensor')}>{d.sensor_name}</DetailItem>
                {d.alarm_event_id && <DetailItem label={t('otids.col.alarm')}><Link className="text-primary hover:underline" to="/alarms">#{d.alarm_event_id}</Link></DetailItem>}
                {d.incident_id && <DetailItem label={t('otids.col.incident')}><Link className="text-primary hover:underline" to={`/incidents/${d.incident_id}`}>#{d.incident_id}</Link></DetailItem>}
                {d.acknowledged_by && <DetailItem label={t('otids.status.acknowledged')}>{d.acknowledged_by}<span className={small}>{fmtWhen(d.acknowledged_at)}</span></DetailItem>}
                {d.resolved_by && <DetailItem label={t(`otids.status.${d.status}`)}>{d.resolved_by}<span className={small}>{fmtWhen(d.resolved_at)}</span></DetailItem>}
            </DetailList>
            <Collapsible className="border-t">
                <CollapsibleTrigger className="group flex w-full items-center gap-1.5 px-4 py-3 text-left text-muted-foreground hover:text-foreground">
                    <ChevronRight size={16} className="transition-transform group-data-[state=open]:rotate-90" aria-hidden />{t('otids.evidence')}
                </CollapsibleTrigger>
                <CollapsibleContent className="px-4 pb-4">
                    <pre className="max-h-64 overflow-auto rounded-md bg-muted p-3 font-mono text-xs">{JSON.stringify(ev, null, 2)}</pre>
                </CollapsibleContent>
            </Collapsible>
        </article>
    );
}
