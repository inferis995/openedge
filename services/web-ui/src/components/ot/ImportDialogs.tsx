// The imports of the OT inventory (docs/modules/OT_ASSETS.md): a CSV/XLSX file with
// its columns mapped in a preview, Zeek/ICSNPP logs, CSAF advisories.
import { useState, type ReactNode } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileUp, Info, TriangleAlert } from '@/components/icons';
import { importRowError } from '@/lib/importRowError';
import { otApi, type AdvisoryImport, type ApplyStats, type Preview, type ZeekStats } from '@/api/otAssets';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { NativeSelect } from '@/components/ui/native-select';

function FilePick({ id, accept, multiple, onFiles, label, files = [] }: {
    id: string; accept: string; multiple?: boolean; onFiles: (f: File[]) => void; label: string; files?: File[];
}) {
    return (
        <div className="space-y-2">
            <label htmlFor={id} className="flex cursor-pointer flex-col items-center gap-2 rounded-md border border-dashed border-input p-6 text-center text-sm hover:bg-accent focus-within:border-ring focus-within:ring-2 focus-within:ring-ring/40"
                onDragOver={(e) => e.preventDefault()}
                onDrop={(e) => { e.preventDefault(); const f = Array.from(e.dataTransfer.files); if (f.length > 0) onFiles(multiple ? f : f.slice(0, 1)); }}>
                <FileUp className="size-6 text-muted-foreground" aria-hidden />
                <span className="font-medium">{label}</span>
                <input id={id} type="file" accept={accept} multiple={multiple} className="sr-only"
                    onChange={(e) => onFiles(Array.from(e.target.files ?? []))} />
            </label>
            {files.length > 0 && <ul className="max-h-40 overflow-y-auto text-sm text-muted-foreground">{files.map((f) => <li key={f.name} className="truncate">{f.name}</li>)}</ul>}
        </div>
    );
}

function Choice({ id, checked, onChange, label, help }: { id: string; checked: boolean; onChange: (v: boolean) => void; label: string; help: string }) {
    return (
        <div className="flex items-start gap-3 text-sm">
            <Checkbox id={id} checked={checked} onCheckedChange={(v) => onChange(v === true)} aria-describedby={`${id}-h`} className="mt-0.5" />
            <div><Label htmlFor={id}>{label}</Label><p id={`${id}-h`} className="text-muted-foreground">{help}</p></div>
        </div>
    );
}

function Stats({ s, lead }: { s: ApplyStats; lead?: ReactNode }) {
    const { t } = useTranslation();
    return (
        <div className="space-y-3 text-sm">
            <DetailList>
                {lead}
                <DetailItem label={t('ota.import.created')}>{String(s.created)}</DetailItem>
                <DetailItem label={t('ota.import.updated')}>{String(s.updated)}</DetailItem>
                <DetailItem label={t('ota.import.unchanged')}>{String(s.unchanged)}</DetailItem>
                {!!s.zones_created && <DetailItem label={t('ota.import.zones_made')}>{String(s.zones_created)}</DetailItem>}
            </DetailList>
            {s.conflicts > 0 && <Alert variant="info"><Info aria-hidden /><p>{t('ota.import.conflicts', { count: s.conflicts })}</p></Alert>}
            {s.errors && s.errors.length > 0 && (
                <Alert variant="warning"><TriangleAlert aria-hidden />
                    <div>
                        <p className="font-medium">{t('ota.import.row_errors', { count: s.errors.length })}</p>
                        <ul className="mt-1 max-h-40 overflow-y-auto">
                            {s.errors.map((e, i) => <li key={i}>{t('ota.import.row', { row: e.row })}: {importRowError(t, e.error)}</li>)}
                        </ul>
                    </div>
                </Alert>
            )}
        </div>
    );
}

/** CSV or XLSX: upload, map the columns on the preview, import. */
export function CsvImportDialog({ org, onClose }: { org: number; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [preview, setPreview] = useState<Preview | null>(null);
    const [mapping, setMapping] = useState<Record<string, string>>({});
    const [overwrite, setOverwrite] = useState(false);
    const [result, setResult] = useState<ApplyStats | null>(null);
    const load = useMutation({
        mutationFn: (f: File) => otApi.preview(org, f),
        onSuccess: (p) => { setPreview(p); setMapping(p.mapping); },
        onError: (e) => showApiError(e, t('ota.import.read_failed')),
    });
    const commit = useMutation({
        mutationFn: () => otApi.commit(org, (preview as Preview).import_id, mapping, overwrite),
        onSuccess: (s) => { setResult(s); void qc.invalidateQueries({ queryKey: ['ota'] }); showApiSuccess(t('ota.import.done')); },
        onError: (e) => showApiError(e, t('ota.import.failed')),
    });
    const en = i18n.language.startsWith('en');
    const mapped = Object.values(mapping).filter(Boolean);
    const identifies = ['name', 'ip', 'mac', 'serial', 'hostname'].some((k) => mapped.includes(k));
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-3xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('ota.import.csv_title')}</DialogTitle>
                    <DialogDescription>{t('ota.import.csv_help')}</DialogDescription>
                </DialogHeader>
                {!preview && <FilePick id="ota-csv" accept=".csv,.txt,.xlsx,.xlsm" label={load.isPending ? t('common.loading') : t('ota.import.pick_csv')}
                    onFiles={(f) => f[0] && load.mutate(f[0])} />}
                {preview && !result && (
                    <div className="space-y-4">
                        <p className="text-sm">{t('ota.import.preview', { file: preview.filename, total: preview.total })}</p>
                        {/* One row per column of the file: the choices stay in reach on a phone too. */}
                        <div className="overflow-hidden rounded-md border">
                            <div aria-hidden className="grid grid-cols-[minmax(0,1fr)_14rem] gap-4 border-b bg-muted/70 px-3 py-2 text-xs font-semibold text-muted-foreground max-sm:hidden"><span>{t('ota.import.column')}</span><span>{t('ota.import.target')}</span></div>
                            <ul className="divide-y sm:max-h-[45vh] sm:overflow-y-auto">{preview.headers.map((h, i) => {
                                const examples = preview.rows.map((r) => r[i]).filter(Boolean).slice(0, 3).join(', ');
                                return (
                                    <li key={i} className="grid items-center gap-x-4 gap-y-1.5 px-3 py-2 text-sm sm:grid-cols-[minmax(0,1fr)_14rem]">
                                        <div className="min-w-0"><p className="font-medium">{h || `#${i + 1}`}</p><p className="truncate text-xs text-muted-foreground" title={examples}>{examples || t('ota.import.no_values')}</p></div>
                                        <NativeSelect aria-label={t('ota.import.map_column', { column: h || i + 1 })} className="w-full"
                                            value={mapping[String(i)] ?? ''} onChange={(e) => setMapping((m) => ({ ...m, [String(i)]: e.target.value }))}>
                                            <option value="">{t('ota.import.skip')}</option>
                                            {preview.targets.map((x) => <option key={x.key} value={x.key}>{en ? x.en : x.it}</option>)}
                                        </NativeSelect>
                                    </li>
                                );
                            })}</ul>
                        </div>
                        <Choice id="ota-csv-over" checked={overwrite} onChange={setOverwrite} label={t('ota.import.overwrite')} help={t('ota.import.overwrite_help')} />
                        {!identifies && <Alert variant="warning"><TriangleAlert aria-hidden /><p>{t('ota.import.need_identity')}</p></Alert>}
                    </div>
                )}
                {result && <Stats s={result} />}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{result ? t('common.close') : t('common.cancel')}</Button>
                    {preview && !result && (
                        <Button onClick={() => commit.mutate()} disabled={!identifies || commit.isPending}>{t('ota.import.go', { count: preview.total })}</Button>
                    )}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** Zeek, Malcolm and ICSNPP logs. */
export function ZeekImportDialog({ org, onClose }: { org: number; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [files, setFiles] = useState<File[]>([]);
    const [pub, setPub] = useState(false);
    const [result, setResult] = useState<ZeekStats | null>(null);
    const go = useMutation({
        mutationFn: () => otApi.zeek(org, files, pub),
        onSuccess: (s) => { setResult(s); void qc.invalidateQueries({ queryKey: ['ota'] }); showApiSuccess(t('ota.import.done')); },
        onError: (e) => showApiError(e, t('ota.import.failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('ota.import.zeek_title')}</DialogTitle>
                    <DialogDescription>{t('ota.import.zeek_help')}</DialogDescription>
                </DialogHeader>
                {!result && (
                    <div className="space-y-4">
                        <FilePick id="ota-zeek" accept=".log,.json,.gz,.txt" multiple files={files} label={files.length ? t('ota.import.files_picked', { count: files.length }) : t('ota.import.pick_zeek')}
                            onFiles={setFiles} />
                        <Choice id="ota-zeek-pub" checked={pub} onChange={setPub} label={t('ota.import.public')} help={t('ota.import.public_help')} />
                    </div>
                )}
                {result && (
                    <div className="space-y-4">
                        <Stats s={result} lead={<>
                            <DetailItem label={t('ota.import.hosts')}>{String(result.hosts)}</DetailItem>
                            <DetailItem label={t('ota.import.flows_seen')}>{String(result.flows)}</DetailItem>
                        </>} />
                        <div className="overflow-hidden rounded-md border"><Table>
                            <TableHeader><TableRow><TableHead>{t('ota.import.file')}</TableHead><TableHead>{t('ota.import.kind')}</TableHead>
                                <TableHead className="text-right">{t('ota.import.records')}</TableHead><TableHead className="text-right">{t('ota.import.used')}</TableHead></TableRow></TableHeader>
                            <TableBody>{result.files.map((f) => (
                                <TableRow key={f.name}><TableCell><div>{f.name}{f.error && <span className="block text-xs text-status-critical">{f.error}</span>}</div></TableCell>
                                    <TableCell>{[f.kind, f.format].filter(Boolean).join(', ')}</TableCell>
                                    <TableCell className="text-right">{f.records.toLocaleString(i18n.language)}</TableCell><TableCell className="text-right">{f.used.toLocaleString(i18n.language)}</TableCell></TableRow>
                            ))}</TableBody>
                        </Table></div>
                    </div>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{result ? t('common.close') : t('common.cancel')}</Button>
                    {!result && <Button onClick={() => go.mutate()} disabled={files.length === 0 || go.isPending}>{go.isPending ? t('common.loading') : t('ota.import.zeek_go')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** CSAF 2.0 advisories (or CISA's KEV catalog). */
export function AdvisoryImportDialog({ org, onClose }: { org: number; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [files, setFiles] = useState<File[]>([]);
    const [result, setResult] = useState<{ imported: AdvisoryImport[]; errors: string[] } | null>(null);
    const go = useMutation({
        mutationFn: () => otApi.importAdvisories(org, files),
        onSuccess: (r) => { setResult(r); void qc.invalidateQueries({ queryKey: ['ota'] }); },
        onError: (e) => showApiError(e, t('ota.adv.import_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('ota.adv.import_title')}</DialogTitle>
                    <DialogDescription>{t('ota.adv.import_help')}</DialogDescription>
                </DialogHeader>
                {!result && <FilePick id="ota-csaf" accept=".json" multiple files={files} label={files.length ? t('ota.import.files_picked', { count: files.length }) : t('ota.adv.pick')}
                    onFiles={setFiles} />}
                {result && (
                    <div className="space-y-3 text-sm">
                        {result.imported.length > 0 && <ul className="divide-y rounded-md border px-3">{result.imported.map((r, i) => (
                            <li key={i} className="py-2">
                                {r.kind === 'kev' ? <p className="font-medium">{t('ota.adv.kev_imported', { count: r.kev })}</p> : <>
                                    <p className="font-medium">{r.title || r.tracking_id}</p>
                                    <p className="text-muted-foreground"><span className="font-mono text-xs">{r.tracking_id}</span> {t('ota.adv.imported', { vulns: r.vulnerabilities, matches: r.matches, fresh: r.new_matches })}</p>
                                </>}
                                {r.updated && <p className="text-xs text-muted-foreground">{t('ota.adv.updated')}</p>}
                            </li>
                        ))}</ul>}
                        {result.errors.map((e, i) => <Alert key={i} variant="destructive"><TriangleAlert aria-hidden /><p className="break-words">{e}</p></Alert>)}
                    </div>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{result ? t('common.close') : t('common.cancel')}</Button>
                    {!result && <Button onClick={() => go.mutate()} disabled={files.length === 0 || go.isPending}>{t('ota.adv.import_go')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
