import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileJson, FileUp, RefreshCw, Server, Trash2 } from '@/components/icons';
import { otApi, type Feed, type ImportRecord } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { OrgPicker } from '@/components/assessment/common';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Section } from '@/components/verticals/kit';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { driverLabel, isCalculated } from '@/lib/gatewayDrivers';
import { fmtWhen } from '@/lib/mesFormat';
import { NativeSelect } from '@/components/ui/native-select';
import { cn } from '@/lib/utils';

const none = <span className="text-muted-foreground">–</span>;
const panel = 'overflow-hidden rounded-lg border bg-card';

/**
 * Impostazioni › Moduli › Inventario OT: the drivers' identify step per
 * gateway (off until switched on), the URLs advisories are fetched from
 * (off until switched on), the imports made.
 */
export default function OtSettingsPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const ident = useQuery({ queryKey: ['ota', 'identify', org], queryFn: () => otApi.identify(org as number), enabled: !!org });
    const feeds = useQuery({ queryKey: ['ota', 'feeds', org], queryFn: () => otApi.feeds(org as number), enabled: !!org });
    const imports = useQuery({ queryKey: ['ota', 'imports', org], queryFn: () => otApi.imports(org as number), enabled: !!org });
    const [name, setName] = useState('');
    const [url, setUrl] = useState('');
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const setId = useMutation({
        mutationFn: ({ gw, on, hours }: { gw: number; on: boolean; hours: number }) => otApi.setIdentify(org as number, gw, on, hours),
        onSuccess: refresh, onError: (e) => showApiError(e, t('ota.set.save_failed')),
    });
    const run = useMutation({
        mutationFn: (gw: number) => otApi.runIdentify(org as number, gw),
        onSuccess: () => showApiSuccess(t('ota.set.identify_asked')), onError: (e) => showApiError(e, t('ota.set.identify_failed')),
    });
    const addFeed = useMutation({
        mutationFn: () => otApi.createFeed(org as number, { name, url, enabled: false }),
        onSuccess: () => { setName(''); setUrl(''); refresh(); }, onError: (e) => showApiError(e, t('ota.set.save_failed')),
    });
    const fetchFeed = useMutation({
        mutationFn: (id: number) => otApi.fetchFeed(org as number, id),
        onSuccess: (r) => { refresh(); showApiSuccess(t('ota.set.fetched', { docs: r.documents, imported: r.imported.length })); },
        onError: (e) => showApiError(e, t('ota.set.fetch_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const readable = (ident.data ?? []).filter((g) => g.supported);
    const mute = (ident.data ?? []).filter((g) => !g.supported && !isCalculated(g.driver_type));
    const made = (imports.data ?? []).filter((x) => x.status !== 'preview');
    const removeFeed = async (f: Feed) => {
        if (!(await confirmAction({ title: t('ota.set.feed_delete_q'), destructive: true }))) return;
        await otApi.removeFeed(org, f.id).then(refresh).catch((e) => showApiError(e, t('ota.set.save_failed')));
    };
    const outcome = (x: ImportRecord) => [
        t('ota.import.result', { created: Number(x.stats.created ?? 0), updated: Number(x.stats.updated ?? 0), unchanged: Number(x.stats.unchanged ?? 0) }),
        x.stats.flows != null && t('ota.import.flows', { count: Number(x.stats.flows) }),
    ].filter(Boolean).join(', ');
    return (
        <div className="space-y-8">
            <SettingsPageHeader title={t('ota.set.title')} description={t('ota.set.help')} secondaryActions={<OrgPicker />} />
            <Section title={t('ota.set.identify')} description={t('ota.set.identify_help')}>
                <QueryState isLoading={ident.isLoading} error={ident.data ? undefined : ident.error} onRetry={() => void ident.refetch()}>
                    <div className={panel}>
                        {readable.length === 0 ? <EmptyState icon={Server} title={t('ota.set.none_readable')} description={t('ota.set.none_readable_help')} /> : (
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('common.gateway')}</TableHead><TableHead>{t('ota.set.driver')}</TableHead><TableHead>{t('ota.set.on')}</TableHead>
                                    <TableHead>{t('ota.set.every')}</TableHead><TableHead>{t('ota.set.last_read')}</TableHead>{writer && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}</TableRow></TableHeader>
                                <TableBody>{readable.map((g) => (
                                    <TableRow key={g.gateway_id}>
                                        <TableCell><div><span className="font-medium">{g.name}</span><span className="block text-xs text-muted-foreground">{[g.site, g.area].filter(Boolean).join(', ')}</span></div></TableCell>
                                        <TableCell>{driverLabel(g.driver_type)}</TableCell>
                                        <TableCell><Switch aria-label={t('ota.set.on')} checked={g.enabled} disabled={!writer}
                                            onCheckedChange={(on) => setId.mutate({ gw: g.gateway_id, on, hours: g.interval_hours })} /></TableCell>
                                        <TableCell><NativeSelect aria-label={t('ota.set.every')} disabled={!writer || !g.enabled}
                                            value={g.interval_hours} onChange={(e) => setId.mutate({ gw: g.gateway_id, on: g.enabled, hours: Number(e.target.value) })}>
                                            {[1, 6, 24, 168, 720].map((h) => <option key={h} value={h}>{t(`ota.set.hours_${h}`)}</option>)}
                                        </NativeSelect></TableCell>
                                        <TableCell><div>{g.last_read_at ? fmtWhen(g.last_read_at) : t('ota.set.never')}
                                            {g.devices_read > 0 && <span className="block text-xs text-muted-foreground">{t('ota.set.devices', { count: g.devices_read })}</span>}
                                            {g.last_error && <span className="block text-xs text-status-warning">{g.last_error}</span>}</div></TableCell>
                                        {writer && <TableCell className={cn('text-right', !g.enabled && 'max-sm:hidden!')}>{g.enabled && <Button size="sm" variant="outline" disabled={run.isPending} onClick={() => run.mutate(g.gateway_id)}>{t('ota.set.run')}</Button>}</TableCell>}
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        )}
                        {mute.length > 0 && <p className="border-t px-4 py-3 text-sm text-muted-foreground">{t('ota.set.mute', { gateways: mute.map((g) => `${g.name} (${driverLabel(g.driver_type)})`).join(', ') })}</p>}
                    </div>
                </QueryState>
            </Section>
            <Section title={t('ota.set.feeds')} description={t('ota.set.feeds_help')}>
                <QueryState isLoading={feeds.isLoading} error={feeds.data ? undefined : feeds.error} onRetry={() => void feeds.refetch()}>
                    <div className={panel}>
                        {(feeds.data ?? []).length === 0 ? <EmptyState icon={FileJson} title={t('ota.set.feeds_none')} description={t('ota.set.feeds_none_help')} /> : (
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('ota.set.feed')}</TableHead><TableHead>{t('ota.set.on')}</TableHead>
                                    <TableHead>{t('ota.set.last_fetch')}</TableHead>{writer && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}</TableRow></TableHeader>
                                <TableBody>{(feeds.data ?? []).map((f) => (
                                    <TableRow key={f.id}>
                                        <TableCell className="max-w-xl"><div className="min-w-0">{f.name && <span className="block font-medium">{f.name}</span>}<span className="block break-all font-mono text-xs text-muted-foreground">{f.url}</span></div></TableCell>
                                        <TableCell><Switch aria-label={t('ota.set.on')} checked={f.enabled} disabled={!writer}
                                            onCheckedChange={(on) => void otApi.updateFeed(org, f.id, { enabled: on }).then(refresh).catch((e) => showApiError(e, t('ota.set.save_failed')))} /></TableCell>
                                        <TableCell><div>{f.last_fetch_at ? fmtWhen(f.last_fetch_at) : t('ota.set.never')}{f.last_status && <span className="block text-xs text-muted-foreground">{f.last_status}</span>}</div></TableCell>
                                        {writer && <TableCell><RowActions label={f.name || f.url} actions={[
                                            { id: 'fetch', label: t('ota.set.fetch'), icon: RefreshCw, primary: true, disabled: fetchFeed.isPending, onSelect: () => fetchFeed.mutate(f.id) },
                                            { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => void removeFeed(f) },
                                        ]} /></TableCell>}
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        )}
                        {writer && (
                            <form className="grid items-end gap-3 border-t p-4 max-sm:mt-2 max-sm:rounded-lg max-sm:border max-sm:bg-card sm:grid-cols-[14rem_minmax(0,1fr)_auto]" onSubmit={(e) => { e.preventDefault(); if (url.trim()) addFeed.mutate(); }}>
                                <Field label={t('ota.set.feed_name')} htmlFor="ota-feed-name"><Input id="ota-feed-name" value={name} onChange={(e) => setName(e.target.value)} /></Field>
                                <Field label="URL" htmlFor="ota-feed-url"><Input id="ota-feed-url" className="font-mono" placeholder="https://…/csaf/…/feed-tlp-white.json" value={url} onChange={(e) => setUrl(e.target.value)} /></Field>
                                <Button type="submit" variant="outline" disabled={!url.trim() || addFeed.isPending}>{t('ota.set.feed_add')}</Button>
                            </form>
                        )}
                    </div>
                </QueryState>
            </Section>
            <Section title={t('ota.set.imports')}>
                <QueryState isLoading={imports.isLoading} error={imports.data ? undefined : imports.error} onRetry={() => void imports.refetch()}>
                    <div className={panel}>
                        {made.length === 0 ? <EmptyState icon={FileUp} title={t('ota.set.imports_none')} description={t('ota.set.imports_none_help')} /> : (
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('ota.import.file')}</TableHead><TableHead>{t('ota.import.kind')}</TableHead>
                                    <TableHead>{t('ota.import.outcome')}</TableHead><TableHead>{t('ota.import.when')}</TableHead><TableHead>{t('ota.import.by')}</TableHead></TableRow></TableHeader>
                                <TableBody>{made.map((x) => (
                                    <TableRow key={x.id}>
                                        <TableCell className="max-w-80 break-words font-medium">{x.filename || none}</TableCell>
                                        <TableCell>{t(`ota.import.kinds.${x.kind}`, { defaultValue: x.kind })}</TableCell>
                                        <TableCell>{outcome(x)}</TableCell>
                                        <TableCell className="whitespace-nowrap">{fmtWhen(x.created_at)}</TableCell>
                                        <TableCell>{x.created_by || none}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        )}
                    </div>
                </QueryState>
            </Section>
        </div>
    );
}
