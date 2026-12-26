import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, FileDown, ListOrdered, X } from '@/components/icons';

import { soeApi, type SoeEvent, type SoeQuery } from '@/api/shiftlog';
import { TagPicker, TagsField } from '@/components/automation/common';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { PriorityMark } from '@/components/ui/priority-mark';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { InfoTip } from '@/components/verticals/kit';
import { useSites } from '@/hooks/useSites';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { gatewayText } from '@/lib/forecastUi';
import { driverLabel } from '@/lib/gatewayDrivers';
import { formatDelta, formatMicro, isoToLocalInput, localInputToIso } from '@/lib/soe';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The sequence of events (docs/modules/SOE.md): state changes of the tags
// flagged SOE and the alarms, ordered on the device's own time when the
// protocol gives one, the first event of each burst standing out.

const ALL = '__all';

const EventText = ({ e }: { e: SoeEvent }) => {
    const { t } = useTranslation();
    if (e.kind === 'alarm') {
        return (
            <span className="inline-flex items-center gap-1.5">
                <PriorityMark level={severityPriority(e.severity)} active={e.transition === 'raise'} label={t(`alarmsPage.severity_${(e.severity || '').toLowerCase()}`, { defaultValue: e.severity })} className="size-[1.125rem]" />
                {t(`soe.transition.${e.transition}`)}{e.message ? `: ${e.message}` : ''}
            </span>
        );
    }
    return <>{e.previous ? <><span className="text-muted-foreground">{e.previous} →</span> {e.value}</> : e.value}</>;
};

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

    const header = (
        <PageHeader title={t('soe.title')} description={t('soe.hint')}
            secondaryActions={selectedOrgId ? (
                <MoreActions actions={[
                    { id: 'pdf', label: t('soe.export_pdf'), icon: FileDown, onSelect: () => void exportAs('pdf') },
                    { id: 'csv', label: t('soe.export_csv'), icon: FileDown, onSelect: () => void exportAs('csv') },
                ]} />
            ) : undefined} />
    );
    if (!selectedOrgId) {
        return <div className="space-y-6">{header}<Card><EmptyState icon={ListOrdered} title={t('shiftlog.pick_org')} /></Card></div>;
    }

    const analysis = (
        <div className="space-y-5">
            <Card>
                <form className="grid gap-4 p-4 sm:grid-cols-2 lg:grid-cols-4" onSubmit={(e) => { e.preventDefault(); setQuery(build()); }}>
                    <Field label={t('soe.from')} htmlFor="soe-from">
                        <Input id="soe-from" type="datetime-local" step={1} value={from} onChange={(e) => setFrom(e.target.value)} />
                    </Field>
                    <Field label={t('soe.to')} htmlFor="soe-to">
                        <Input id="soe-to" type="datetime-local" step={1} value={to} onChange={(e) => setTo(e.target.value)} />
                    </Field>
                    <Field label={t('common.site')} htmlFor="soe-site">
                        <Select value={site} onValueChange={setSite}>
                            <SelectTrigger id="soe-site"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value={ALL}>{t('shiftlog.all_sites')}</SelectItem>
                                {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </Field>
                    <Field label={t('soe.window')} htmlFor="soe-window" action={<InfoTip label={t('soe.window')} className="-my-2">{t('soe.window_help')}</InfoTip>}>
                        <div className="flex items-center gap-2">
                            <Input id="soe-window" type="number" min={0} max={3600000} value={windowMs} className="text-right"
                                onChange={(e) => setWindowMs(Math.max(0, Number(e.target.value) || 0))} />
                            <span className="text-sm text-muted-foreground">ms</span>
                        </div>
                    </Field>
                    <Field label={t('soe.tags_filter')} optional className="sm:col-span-2"><TagsField value={tags} onChange={setTags} /></Field>
                    <div className="flex flex-wrap items-end justify-between gap-4 sm:col-span-2">
                        <div className="flex h-9 items-center gap-2.5">
                            <Switch id="soe-alarms" checked={alarms} onCheckedChange={setAlarms} />
                            <Label htmlFor="soe-alarms" className="cursor-pointer">{t('soe.with_alarms')}</Label>
                        </div>
                        <Button type="submit" className="max-sm:w-full">{t('soe.show')}</Button>
                    </div>
                </form>
            </Card>

            {!query
                ? <Card><EmptyState icon={ListOrdered} title={t('soe.pick_window')} description={t('soe.pick_window_hint')} /></Card>
                : (
                    <QueryState isLoading={events.isLoading} error={events.error} onRetry={() => void events.refetch()}>
                        {events.data?.truncated && (
                            <Alert variant="warning"><AlertTriangle /><AlertDescription>{t('soe.truncated')}</AlertDescription></Alert>
                        )}
                        {list.length === 0
                            ? <Card><EmptyState icon={ListOrdered} title={t('soe.empty')} description={t('soe.empty_hint')} /></Card>
                            : (
                                <section className="space-y-2">
                                    <div className="flex items-center gap-1">
                                        <p className="text-sm">{t('soe.summary', { total: sources.total, device: sources.device, bursts: list[list.length - 1].burst })}</p>
                                        <InfoTip label={t('soe.legend_title')}>{t('soe.legend')}</InfoTip>
                                    </div>
                                    <Card className="overflow-hidden">
                                        <Table>
                                            <TableHeader>
                                                <TableRow>
                                                    <TableHead>{t('soe.time')}</TableHead>
                                                    <TableHead className="text-right">{t('soe.delay')}</TableHead>
                                                    <TableHead>{t('soe.tag')}</TableHead>
                                                    <TableHead>{t('soe.event')}</TableHead>
                                                    <TableHead>{t('soe.burst')}</TableHead>
                                                    <TableHead>{t('soe.time_source')}</TableHead>
                                                </TableRow>
                                            </TableHeader>
                                            <TableBody>
                                                {list.map((e, i) => {
                                                    const [day, time] = formatMicro(e.ts).split(' ');
                                                    return (
                                                        <TableRow key={`${e.kind}-${e.id}-${e.transition ?? ''}`}
                                                            className={cn(e.first_out && 'bg-muted/60', e.first_out && i > 0 && 'sm:border-t-2 sm:border-t-input')}>
                                                            <TableCell className="whitespace-nowrap"><span><span className="text-muted-foreground">{day}</span> {time}</span></TableCell>
                                                            <TableCell className="whitespace-nowrap text-right">{e.first_out ? <span className="text-muted-foreground">–</span> : formatDelta(e.delta_us)}</TableCell>
                                                            <TableCell>
                                                                <div className="min-w-0">
                                                                    <div className={e.first_out ? 'font-semibold' : undefined}>{e.tag}</div>
                                                                    <div className="text-xs text-muted-foreground">{[e.gateway && gatewayText(e.gateway), e.site].filter(Boolean).join(', ')}</div>
                                                                </div>
                                                            </TableCell>
                                                            <TableCell className={e.first_out ? 'font-semibold' : undefined}><span><EventText e={e} /></span></TableCell>
                                                            <TableCell className={cn('whitespace-nowrap', !e.first_out && 'text-muted-foreground')}>
                                                                <span className="inline-flex items-center gap-2">{e.burst}{e.first_out && <Badge>{t('soe.first_out')}</Badge>}</span>
                                                            </TableCell>
                                                            <TableCell>
                                                                <span>{t(e.ts_source ? 'soe.device' : 'soe.received')}{e.protocol && <span className="text-muted-foreground">, {driverLabel(e.protocol)}</span>}</span>
                                                            </TableCell>
                                                        </TableRow>
                                                    );
                                                })}
                                            </TableBody>
                                        </Table>
                                    </Card>
                                </section>
                            )}
                    </QueryState>
                )}
        </div>
    );

    return (
        <div className="space-y-5">
            {header}
            {isAdmin ? (
                <Tabs defaultValue="events">
                    <TabsList>
                        <TabsTrigger value="events">{t('soe.tab_events')}</TabsTrigger>
                        <TabsTrigger value="tags">{t('soe.tags_title')}</TabsTrigger>
                    </TabsList>
                    <TabsContent value="events">{analysis}</TabsContent>
                    <TabsContent value="tags"><SoeTags /></TabsContent>
                </Tabs>
            ) : analysis}
        </div>
    );
}

/** The tags flagged SOE, for the administrators. */
function SoeTags() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const flagged = useQuery({ queryKey: ['soe-tags'], queryFn: () => soeApi.tags(true) });
    const set = useMutation({
        mutationFn: ({ id, on }: { id: number; on: boolean }) => soeApi.setTag(id, on),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['soe-tags'] }),
        onError: (e) => showApiError(e, t('soe.flag_failed')),
    });
    const rows = flagged.data ?? [];
    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
                <p className="max-w-[72ch] text-sm text-muted-foreground">{t('soe.tags_hint')}</p>
                <div className="w-full sm:w-64"><TagPicker onChange={(id) => set.mutate({ id, on: true })} placeholder={t('soe.add_tag')} /></div>
            </div>
            <QueryState isLoading={flagged.isLoading} error={flagged.error} onRetry={() => void flagged.refetch()}>
                <Card className="overflow-hidden">
                    {rows.length === 0
                        ? <EmptyState icon={ListOrdered} title={t('soe.no_tags')} description={t('soe.no_tags_hint')} />
                        : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('soe.tag')}</TableHead>
                                        <TableHead>{t('common.gateway')}</TableHead>
                                        <TableHead>{t('soe.protocol')}</TableHead>
                                        <TableHead>{t('soe.time_source')}</TableHead>
                                        <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {rows.map((tg) => (
                                        <TableRow key={tg.id}>
                                            <TableCell className="font-medium">{tg.alias || <span className="font-mono">{tg.code}</span>}</TableCell>
                                            <TableCell>{gatewayText(tg.gateway)}</TableCell>
                                            <TableCell>{driverLabel(tg.protocol)}</TableCell>
                                            <TableCell>{t(tg.source_time ? 'soe.device' : 'soe.received')}</TableCell>
                                            <TableCell className="text-right">
                                                <IconButton size="sm" icon={X} label={t('soe.remove_tag', { name: tg.alias || tg.code })} onClick={() => set.mutate({ id: tg.id, on: false })} />
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                </Card>
            </QueryState>
        </div>
    );
}
