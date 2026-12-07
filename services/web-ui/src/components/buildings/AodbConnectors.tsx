import { useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Braces, Pencil, Plus, RefreshCw, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { airportApi, type AodbConnector, type ImportResult } from '@/api/buildings';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { StatusBadge } from '@/components/ui/status-badge';
import { Section } from '@/components/verticals/kit';
import { apiError } from '@/lib/buildings';

/** The fields a connector maps (internal/airport/ingest.go), the main ones first. */
const MAIN_FIELDS = ['flight', 'direction', 'scheduled', 'estimated', 'actual', 'gate', 'passengers', 'status'];
const MORE_FIELDS = ['date', 'airline', 'stand', 'aircraft_type', 'sta', 'std', 'eta', 'etd', 'ata', 'atd'];
const selectClass = 'h-9 w-full rounded-md border border-input bg-background px-2 text-sm';

type Draft = Partial<AodbConnector> & { secret?: string };

const empty = (): Draft => ({ name: '', kind: 'csv', config: { delimiter: ';' }, mapping: {}, enabled: true });

/**
 * The AODB connectors on the airport page: where the flight plan comes from
 * (a CSV the operations office exports, or the AODB's REST API pulled every
 * few minutes), each field of a flight mapped to the AODB's column by a
 * form; pull now, upload a CSV.
 */
export default function AodbConnectors() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const connectors = useQuery({ queryKey: ['airport-connectors'], queryFn: airportApi.connectors });
    const [edit, setEdit] = useState<Draft | null>(null);
    const [showMore, setShowMore] = useState(false);
    const [json, setJson] = useState<string | null>(null);
    const file = useRef<HTMLInputElement>(null);
    const [csvFor, setCsvFor] = useState<number | null>(null);
    const done = (r: ImportResult) => {
        toast.success(t('bld.air.imported', { created: r.created, updated: r.updated, unchanged: r.unchanged, errors: r.errors }));
        qc.invalidateQueries({ queryKey: ['airport-flights'] });
        qc.invalidateQueries({ queryKey: ['airport-connectors'] });
    };
    const run = useMutation({ mutationFn: (id: number) => airportApi.runConnector(id), onSuccess: done, onError: (e) => toast.error(apiError(e)) });
    const upload = useMutation({ mutationFn: (a: { id: number; f: File }) => airportApi.importCsv(a.id, a.f), onSuccess: done, onError: (e) => toast.error(apiError(e)) });
    const save = useMutation({
        mutationFn: (d: Draft) => airportApi.saveConnector(d),
        onSuccess: () => { setEdit(null); qc.invalidateQueries({ queryKey: ['airport-connectors'] }); toast.success(t('bld.saved')); },
        onError: (e) => toast.error(apiError(e)),
    });
    const list = connectors.data ?? [];
    const setMap = (field: string, col: string) => {
        if (!edit) return;
        const mapping = { ...(edit.mapping ?? {}) };
        if (col.trim()) mapping[field] = col; else delete mapping[field];
        setEdit({ ...edit, mapping });
    };
    const submit = () => {
        if (!edit) return;
        if (json !== null) {
            try {
                save.mutate({ ...edit, mapping: JSON.parse(json) as Record<string, string> });
            } catch (e) {
                toast.error(t('vx.json_invalid', { error: e instanceof Error ? e.message : String(e) }));
            }
            return;
        }
        save.mutate(edit);
    };

    return (
        <Section title={t('vx.aodb.title')} description={t('vx.aodb.help')}
            actions={<Button size="sm" variant="outline" className="gap-1" onClick={() => { setEdit(empty()); setJson(null); }}><Plus className="h-4 w-4" />{t('vx.aodb.new')}</Button>}>
            <input ref={file} type="file" accept=".csv,text/csv" className="hidden" onChange={(e) => {
                const f = e.target.files?.[0];
                if (f && csvFor) upload.mutate({ id: csvFor, f });
                e.target.value = '';
            }} />
            {list.length === 0 ? (
                <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">{t('vx.aodb.empty')}</p>
            ) : (
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('compliance.name')}</TableHead>
                                <TableHead>{t('vx.aodb.kind')}</TableHead>
                                <TableHead>{t('vx.aodb.last_run')}</TableHead>
                                <TableHead>{t('vx.state')}</TableHead>
                                <TableHead />
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {list.map((c) => (
                                <TableRow key={c.id}>
                                    <TableCell className="font-medium">{c.name}</TableCell>
                                    <TableCell>{t(`vx.aodb.kinds.${c.kind}`)}{c.kind === 'rest' && c.config.interval_min ? ` · ${t('vx.aodb.every', { n: c.config.interval_min })}` : ''}</TableCell>
                                    <TableCell className="text-xs">{c.last_run_at ? new Date(c.last_run_at).toLocaleString() : '—'}</TableCell>
                                    <TableCell>
                                        {!c.enabled ? <StatusBadge tone="neutral">{t('bld.fdd.disabled')}</StatusBadge>
                                            : !c.last_status ? <StatusBadge tone="neutral">{t('vx.aodb.never')}</StatusBadge>
                                                : c.last_status.startsWith('error') ? <span title={c.last_status}><StatusBadge tone="critical">{t('vx.aodb.failed')}</StatusBadge></span>
                                                    : <span title={c.last_status}><StatusBadge tone="good">{t('vx.aodb.ok')}</StatusBadge></span>}
                                        {c.last_status && <div className="mt-0.5 max-w-72 truncate text-xs text-muted-foreground" title={c.last_status}>{c.last_status}</div>}
                                    </TableCell>
                                    <TableCell className="whitespace-nowrap text-right">
                                        {c.kind === 'csv' ? (
                                            <Button size="sm" variant="outline" className="gap-1" disabled={upload.isPending} onClick={() => { setCsvFor(c.id); file.current?.click(); }}>
                                                <Upload className="h-3.5 w-3.5" />{t('bld.air.import_csv')}
                                            </Button>
                                        ) : (
                                            <Button size="sm" variant="outline" className="gap-1" disabled={run.isPending} onClick={() => run.mutate(c.id)}>
                                                <RefreshCw className="h-3.5 w-3.5" />{t('vx.aodb.run')}
                                            </Button>
                                        )}
                                        <Button size="icon" variant="ghost" aria-label={t('common.edit')} onClick={() => { setEdit({ ...c }); setJson(null); }}><Pencil className="h-4 w-4" /></Button>
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}
            <Dialog open={!!edit} onOpenChange={(o) => !o && setEdit(null)}>
                <DialogContent className="max-h-[90vh] max-w-2xl overflow-y-auto">
                    <DialogHeader><DialogTitle>{edit?.id ? edit.name : t('vx.aodb.new')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="grid gap-4">
                            <div className="grid gap-3 sm:grid-cols-2">
                                <div className="grid gap-1"><Label htmlFor="aodb-name">{t('compliance.name')}</Label>
                                    <Input id="aodb-name" value={edit.name ?? ''} placeholder="AODB" onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></div>
                                <div className="grid gap-1"><Label htmlFor="aodb-kind">{t('vx.aodb.kind')}</Label>
                                    <select id="aodb-kind" className={selectClass} value={edit.kind} onChange={(e) => setEdit({ ...edit, kind: e.target.value as AodbConnector['kind'] })}>
                                        <option value="csv">{t('vx.aodb.kinds.csv')}</option>
                                        <option value="rest">{t('vx.aodb.kinds.rest')}</option>
                                    </select></div>
                                {edit.kind === 'csv' ? (
                                    <div className="grid gap-1"><Label htmlFor="aodb-delim">{t('vx.aodb.delimiter')}</Label>
                                        <select id="aodb-delim" className={selectClass} value={edit.config?.delimiter ?? ';'} onChange={(e) => setEdit({ ...edit, config: { ...edit.config, delimiter: e.target.value } })}>
                                            <option value=";">{t('vx.aodb.delim.semicolon')}</option>
                                            <option value=",">{t('vx.aodb.delim.comma')}</option>
                                            <option value={'\t'}>{t('vx.aodb.delim.tab')}</option>
                                            <option value="|">|</option>
                                        </select></div>
                                ) : (
                                    <>
                                        <div className="grid gap-1 sm:col-span-2"><Label htmlFor="aodb-url">URL</Label>
                                            <Input id="aodb-url" value={edit.config?.url ?? ''} placeholder="https://aodb.example/api/flights" onChange={(e) => setEdit({ ...edit, config: { ...edit.config, url: e.target.value } })} /></div>
                                        <div className="grid gap-1"><Label htmlFor="aodb-items">{t('vx.aodb.items_path')}</Label>
                                            <Input id="aodb-items" value={edit.config?.items_path ?? ''} placeholder="data.flights" onChange={(e) => setEdit({ ...edit, config: { ...edit.config, items_path: e.target.value } })} /></div>
                                        <div className="grid gap-1"><Label htmlFor="aodb-int">{t('vx.aodb.interval')}</Label>
                                            <Input id="aodb-int" type="number" min={1} value={edit.config?.interval_min ?? 5} onChange={(e) => setEdit({ ...edit, config: { ...edit.config, interval_min: Number(e.target.value) } })} /></div>
                                        <div className="grid gap-1 sm:col-span-2"><Label htmlFor="aodb-secret">{t('vx.aodb.secret')}</Label>
                                            <Input id="aodb-secret" type="password" autoComplete="new-password" value={edit.secret ?? ''}
                                                placeholder={edit.has_secret ? t('vx.aodb.secret_kept') : ''} onChange={(e) => setEdit({ ...edit, secret: e.target.value })} /></div>
                                    </>
                                )}
                            </div>
                            <div className="space-y-2">
                                <div className="flex items-center justify-between">
                                    <h3 className="text-sm font-semibold">{t('vx.aodb.mapping')}</h3>
                                    <Button type="button" variant="ghost" size="sm" className="gap-1"
                                        onClick={() => setJson(json === null ? JSON.stringify(edit.mapping ?? {}, null, 2) : null)}>
                                        <Braces className="h-3.5 w-3.5" />{json === null ? t('vx.advanced') : t('vx.show_form')}
                                    </Button>
                                </div>
                                <p className="text-xs text-muted-foreground">{t('vx.aodb.mapping_hint')}</p>
                                {json !== null ? (
                                    <Textarea rows={8} className="font-mono text-xs" aria-label="JSON" value={json} onChange={(e) => setJson(e.target.value)} />
                                ) : (
                                    <div className="grid gap-2 sm:grid-cols-2">
                                        {[...MAIN_FIELDS, ...(showMore ? MORE_FIELDS : [])].map((f) => (
                                            <div key={f} className="grid grid-cols-[9rem_1fr] items-center gap-2">
                                                <Label htmlFor={`map-${f}`} className="text-xs">{t(`vx.aodb.field.${f}`)}</Label>
                                                <Input id={`map-${f}`} className="h-9" placeholder={f} value={edit.mapping?.[f] ?? ''} onChange={(e) => setMap(f, e.target.value)} />
                                            </div>
                                        ))}
                                        <Button type="button" variant="link" size="sm" className="justify-start px-0 sm:col-span-2" onClick={() => setShowMore(!showMore)}>
                                            {showMore ? t('vx.aodb.fewer_fields') : t('vx.aodb.more_fields')}
                                        </Button>
                                    </div>
                                )}
                            </div>
                            <label className="flex items-center gap-2 text-sm"><Switch checked={edit.enabled !== false} onCheckedChange={(v) => setEdit({ ...edit, enabled: v })} /> {t('vx.aodb.enabled')}</label>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!edit?.name || save.isPending} onClick={submit}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </Section>
    );
}
