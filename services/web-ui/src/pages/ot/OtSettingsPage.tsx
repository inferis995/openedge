import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Boxes, Play, Plus, RefreshCw, Trash2 } from '@/components/icons';
import { otApi } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { OrgPicker } from '@/components/assessment/common';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { NativeSelect } from '@/components/ui/native-select';

/**
 * Impostazioni › Moduli › Inventario OT: the drivers' identify step per
 * gateway (off until switched on), the URLs advisories are fetched from
 * (off until switched on), the imports made.
 */
export default function OtSettingsPage() {
    const { t, i18n } = useTranslation();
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
    const lang = i18n.language;
    const fmt = (s: string | null) => (s ? new Date(s).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' }) : '—');
    return (
        <div className="space-y-6">
            <PageHeader title={t('ota.set.title')} icon={Boxes} description={t('ota.set.help')} secondaryActions={<OrgPicker />} />
            <section className="space-y-2">
                <h2 className="text-base font-semibold">{t('ota.set.identify')}</h2>
                <p className="text-sm text-muted-foreground">{t('ota.set.identify_help')}</p>
                <QueryState isLoading={ident.isLoading} error={ident.error} onRetry={() => void ident.refetch()}>
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow><TableHead>{t('common.gateway')}</TableHead><TableHead>{t('ota.set.driver')}</TableHead><TableHead>{t('ota.set.on')}</TableHead>
                            <TableHead>{t('ota.set.every')}</TableHead><TableHead>{t('ota.set.last_read')}</TableHead><TableHead /></TableRow></TableHeader>
                        <TableBody>{(ident.data ?? []).map((g) => (
                            <TableRow key={g.gateway_id}>
                                <TableCell className="text-sm">{g.name}<div className="text-xs text-muted-foreground">{g.site} › {g.area}</div></TableCell>
                                <TableCell className="text-xs">{g.driver_type}{!g.supported && <div className="text-muted-foreground">{t('ota.set.unsupported')}</div>}</TableCell>
                                <TableCell><Switch aria-label={t('ota.set.on')} checked={g.enabled} disabled={!writer || !g.supported}
                                    onCheckedChange={(on) => setId.mutate({ gw: g.gateway_id, on, hours: g.interval_hours })} /></TableCell>
                                <TableCell><NativeSelect aria-label={t('ota.set.every')} disabled={!writer || !g.enabled} 
                                    value={g.interval_hours} onChange={(e) => setId.mutate({ gw: g.gateway_id, on: g.enabled, hours: Number(e.target.value) })}>
                                    {[1, 6, 24, 168, 720].map((h) => <option key={h} value={h}>{t(`ota.set.hours_${h}`)}</option>)}
                                </NativeSelect></TableCell>
                                <TableCell className="text-xs">{fmt(g.last_read_at)}{g.devices_read > 0 && ` · ${t('ota.set.devices', { count: g.devices_read })}`}
                                    {g.last_error && <div className="text-amber-700 dark:text-amber-400">{g.last_error}</div>}</TableCell>
                                <TableCell>{writer && g.enabled && <Button size="sm" variant="outline" onClick={() => run.mutate(g.gateway_id)}><Play className="mr-1 size-4" aria-hidden />{t('ota.set.run')}</Button>}</TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                </QueryState>
            </section>
            <section className="space-y-2">
                <h2 className="text-base font-semibold">{t('ota.set.feeds')}</h2>
                <p className="text-sm text-muted-foreground">{t('ota.set.feeds_help')}</p>
                {writer && (
                    <form className="flex flex-wrap gap-2" onSubmit={(e) => { e.preventDefault(); if (url.trim()) addFeed.mutate(); }}>
                        <Input className="w-48" placeholder={t('ota.set.feed_name')} aria-label={t('ota.set.feed_name')} value={name} onChange={(e) => setName(e.target.value)} />
                        <Input className="min-w-72 flex-1" placeholder="https://…/csaf/…/feed-tlp-white.json" aria-label="URL" value={url} onChange={(e) => setUrl(e.target.value)} />
                        <Button size="sm" type="submit" disabled={!url.trim() || addFeed.isPending}><Plus className="mr-1 size-4" aria-hidden />{t('common.add')}</Button>
                    </form>
                )}
                <div className="overflow-x-auto rounded-md border"><Table>
                    <TableHeader><TableRow><TableHead>{t('ota.set.feed_name')}</TableHead><TableHead>URL</TableHead><TableHead>{t('ota.set.on')}</TableHead>
                        <TableHead>{t('ota.set.last_fetch')}</TableHead><TableHead /></TableRow></TableHeader>
                    <TableBody>{(feeds.data ?? []).map((f) => (
                        <TableRow key={f.id}>
                            <TableCell className="text-sm">{f.name || '—'}</TableCell><TableCell className="max-w-96 truncate font-mono text-xs" title={f.url}>{f.url}</TableCell>
                            <TableCell><Switch aria-label={t('ota.set.on')} checked={f.enabled} disabled={!writer}
                                onCheckedChange={(on) => void otApi.updateFeed(org, f.id, { enabled: on }).then(refresh).catch((e) => showApiError(e, t('ota.set.save_failed')))} /></TableCell>
                            <TableCell className="text-xs">{fmt(f.last_fetch_at)}<div className="text-muted-foreground">{f.last_status}</div></TableCell>
                            <TableCell className="whitespace-nowrap">{writer && <>
                                <Button size="sm" variant="outline" onClick={() => fetchFeed.mutate(f.id)} disabled={fetchFeed.isPending}><RefreshCw className="mr-1 size-4" aria-hidden />{t('ota.set.fetch')}</Button>
                                <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={() => void (async () => {
                                    if (!(await confirmAction({ title: t('ota.set.feed_delete_q'), destructive: true }))) return;
                                    await otApi.removeFeed(org, f.id);
                                    refresh();
                                })()}><Trash2 className="size-4" /></Button>
                            </>}</TableCell>
                        </TableRow>
                    ))}</TableBody>
                </Table></div>
            </section>
            <section className="space-y-2">
                <h2 className="text-base font-semibold">{t('ota.set.imports')}</h2>
                <div className="overflow-x-auto rounded-md border"><Table>
                    <TableHeader><TableRow><TableHead>{t('ota.import.when')}</TableHead><TableHead>{t('ota.import.kind')}</TableHead><TableHead>{t('ota.import.file')}</TableHead>
                        <TableHead>{t('ota.import.outcome')}</TableHead><TableHead>{t('ota.import.by')}</TableHead></TableRow></TableHeader>
                    <TableBody>{(imports.data ?? []).filter((x) => x.status !== 'preview').map((x) => (
                        <TableRow key={x.id}>
                            <TableCell className="text-xs">{fmt(x.created_at)}</TableCell><TableCell className="text-xs uppercase">{x.kind}</TableCell>
                            <TableCell className="max-w-80 truncate text-xs" title={x.filename}>{x.filename}</TableCell>
                            <TableCell className="text-xs">{t('ota.import.result', { created: Number(x.stats.created ?? 0), updated: Number(x.stats.updated ?? 0), unchanged: Number(x.stats.unchanged ?? 0) })}
                                {x.stats.flows != null && ` · ${t('ota.import.flows', { count: Number(x.stats.flows) })}`}</TableCell>
                            <TableCell className="text-xs">{x.created_by}</TableCell>
                        </TableRow>
                    ))}</TableBody>
                </Table></div>
            </section>
        </div>
    );
}
