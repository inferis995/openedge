import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileDown, ListOrdered, Search, Settings2, X } from '@/components/icons';

import { soeApi, type SoeEvent, type SoeQuery } from '@/api/shiftlog';
import { TagPicker, TagsField } from '@/components/automation/common';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useSites } from '@/hooks/useSites';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { formatDelta, formatMicro, isoToLocalInput, localInputToIso } from '@/lib/soe';
import { severityTone } from '@/lib/status';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The sequence of events (docs/modules/SOE.md): state changes of the tags
// flagged SOE and the alarms, ordered on the device's own time when the
// protocol gives one, the first event of each burst highlighted.

const ALL = '__all';

function eventText(e: SoeEvent, transition: (tr: string) => string): string {
    if (e.kind === 'alarm') return `${transition(e.transition ?? '')}${e.message ? `: ${e.message}` : ''}`;
    return e.previous ? `${e.previous} → ${e.value}` : e.value;
}

export default function SoePage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const { sites = [] } = useSites(selectedOrgId);
    const [from, setFrom] = useState(() => isoToLocalInput(new Date(Date.now() - 3600_000)));
    const [to, setTo] = useState(() => isoToLocalInput(new Date()));
    const [site, setSite] = useState(ALL);
    const [tags, setTags] = useState<number[]>([]);
    const [windowMs, setWindowMs] = useState(1000);
    const [alarms, setAlarms] = useState(true);
    const [query, setQuery] = useState<SoeQuery | null>(null);
    const [config, setConfig] = useState(false);

    const build = (): SoeQuery => ({
        from: localInputToIso(from), to: localInputToIso(to), site_id: site === ALL ? undefined : Number(site),
        tag_ids: tags.length ? tags.join(',') : undefined, window_ms: windowMs, alarms,
    });
    const events = useQuery({
        queryKey: ['soe', query, selectedOrgId], queryFn: () => soeApi.events(query as SoeQuery), enabled: !!selectedOrgId && !!query,
    });
    const list = useMemo(() => events.data?.events ?? [], [events.data]);
    const sources = useMemo(() => ({ device: list.filter((e) => e.ts_source).length, total: list.length }), [list]);
    const exportAs = async (kind: 'csv' | 'pdf') => {
        try {
            const q = build();
            const blob = kind === 'csv' ? await soeApi.exportCsv(q) : await soeApi.exportPdf(q, i18n.language.startsWith('en') ? 'en' : 'it');
            saveBlob(blob, `soe-${from.replace(/[:T]/g, '')}.${kind}`);
        } catch (e) {
            showApiError(e, t('soe.export_failed'));
        }
    };

    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('shiftlog.pick_org')}</p>;
    return (
        <div className="space-y-4">
            <PageHeader title={t('soe.title')} icon={ListOrdered} description={t('soe.hint')}
                secondaryActions={<>
                    <Button variant="outline" size="sm" onClick={() => void exportAs('csv')}><FileDown size={16} className="mr-1" />CSV</Button>
                    <Button variant="outline" size="sm" onClick={() => void exportAs('pdf')}><FileDown size={16} className="mr-1" />PDF</Button>
                    {isAdmin && <Button variant="outline" size="sm" onClick={() => setConfig(!config)}><Settings2 size={16} className="mr-1" />{t('soe.tags_title')}</Button>}
                </>}
                actions={<Button onClick={() => setQuery(build())}><Search size={16} className="mr-1" />{t('soe.show')}</Button>} />

            {config && isAdmin && <SoeTagsCard />}

            <Card>
                <CardContent className="grid gap-3 pt-4 sm:grid-cols-2 lg:grid-cols-6">
                    <div className="grid gap-1"><Label>{t('soe.from')}</Label><Input type="datetime-local" step={1} value={from} onChange={(e) => setFrom(e.target.value)} /></div>
                    <div className="grid gap-1"><Label>{t('soe.to')}</Label><Input type="datetime-local" step={1} value={to} onChange={(e) => setTo(e.target.value)} /></div>
                    <div className="grid gap-1"><Label>{t('shiftlog.site')}</Label>
                        <Select value={site} onValueChange={setSite}>
                            <SelectTrigger><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value={ALL}>{t('shiftlog.all')}</SelectItem>
                                {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </div>
                    <div className="grid gap-1"><Label>{t('soe.window')}</Label>
                        <Input type="number" min={0} max={3600000} value={windowMs} onChange={(e) => setWindowMs(Math.max(0, Number(e.target.value) || 0))} />
                    </div>
                    <label className="flex items-end gap-2 pb-2 text-sm"><Switch checked={alarms} onCheckedChange={setAlarms} />{t('soe.with_alarms')}</label>
                    <div className="grid gap-1 lg:col-span-6"><Label>{t('soe.tags_filter')}</Label><TagsField value={tags} onChange={setTags} /></div>
                </CardContent>
            </Card>

            {!query
                ? <EmptyState icon={ListOrdered} title={t('soe.pick_window')} description={t('soe.pick_window_hint')} />
                : (
                    <QueryState isLoading={events.isLoading} error={events.error} onRetry={() => void events.refetch()}>
                        <Card>
                            <CardHeader className="pb-2">
                                <CardTitle className="text-sm font-normal text-muted-foreground">
                                    {t('soe.summary', { total: sources.total, device: sources.device, bursts: list.length ? list[list.length - 1].burst : 0 })}
                                    {events.data?.truncated && <span className="ml-2 text-status-warning">{t('soe.truncated')}</span>}
                                </CardTitle>
                            </CardHeader>
                            <CardContent className="overflow-x-auto">
                                {list.length === 0 ? <p className="text-sm text-muted-foreground">{t('soe.empty')}</p> : (
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead>{t('soe.burst')}</TableHead>
                                                <TableHead>{t('soe.time')}</TableHead>
                                                <TableHead>{t('soe.time_source')}</TableHead>
                                                <TableHead className="text-right">Δ</TableHead>
                                                <TableHead>{t('soe.where')}</TableHead>
                                                <TableHead>{t('soe.tag')}</TableHead>
                                                <TableHead>{t('soe.event')}</TableHead>
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {list.map((e) => (
                                                <TableRow key={`${e.kind}-${e.id}-${e.transition ?? ''}`} className={e.first_out ? 'bg-status-critical/10 font-medium' : undefined}>
                                                    <TableCell className="whitespace-nowrap">{e.burst}{e.first_out && <StatusBadge tone="critical" className="ml-2">{t('soe.first_out')}</StatusBadge>}</TableCell>
                                                    <TableCell className="whitespace-nowrap font-mono text-xs">{formatMicro(e.ts)}</TableCell>
                                                    <TableCell>
                                                        {e.ts_source
                                                            ? <StatusBadge tone="good" dot={false}>{t('soe.device')}</StatusBadge>
                                                            : <StatusBadge tone="warning" dot={false} >{t('soe.received')}</StatusBadge>}
                                                    </TableCell>
                                                    <TableCell className="whitespace-nowrap text-right font-mono text-xs">{e.first_out ? '' : formatDelta(e.delta_us)}</TableCell>
                                                    <TableCell className="text-xs">{e.site} / {e.gateway}{e.protocol ? ` (${e.protocol})` : ''}</TableCell>
                                                    <TableCell>{e.tag}</TableCell>
                                                    <TableCell>
                                                        {e.kind === 'alarm'
                                                            ? <StatusBadge tone={severityTone(e.severity)}>{eventText(e, (tr) => t(`soe.transition.${tr}`))}</StatusBadge>
                                                            : <span className="font-mono">{eventText(e, (tr) => t(`soe.transition.${tr}`))}</span>}
                                                    </TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                )}
                                <p className="mt-3 text-xs text-muted-foreground">{t('soe.legend')}</p>
                            </CardContent>
                        </Card>
                    </QueryState>
                )}
        </div>
    );
}

/** The tags flagged SOE, for the administrators. */
function SoeTagsCard() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const flagged = useQuery({ queryKey: ['soe-tags'], queryFn: () => soeApi.tags(true) });
    const set = useMutation({
        mutationFn: ({ id, on }: { id: number; on: boolean }) => soeApi.setTag(id, on),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['soe-tags'] }),
        onError: (e) => showApiError(e, t('soe.flag_failed')),
    });
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="text-base">{t('soe.tags_title')}</CardTitle>
                <p className="text-sm text-muted-foreground">{t('soe.tags_hint')}</p>
            </CardHeader>
            <CardContent className="space-y-3">
                <div className="max-w-md"><TagPicker onChange={(id) => set.mutate({ id, on: true })} placeholder={t('soe.add_tag')} /></div>
                <div className="flex flex-wrap gap-2">
                    {(flagged.data ?? []).map((tg) => (
                        <span key={tg.id} className="inline-flex items-center gap-1.5 rounded border px-2 py-1 text-xs">
                            {tg.alias || tg.code} · {tg.gateway} ({tg.protocol})
                            <StatusBadge tone={tg.source_time ? 'good' : 'warning'} dot={false}>{tg.source_time ? t('soe.device') : t('soe.received')}</StatusBadge>
                            <button type="button" aria-label={t('common.delete')} onClick={() => set.mutate({ id: tg.id, on: false })}><X size={16} /></button>
                        </span>
                    ))}
                    {flagged.data?.length === 0 && <span className="text-sm text-muted-foreground">{t('soe.no_tags')}</span>}
                </div>
            </CardContent>
        </Card>
    );
}
