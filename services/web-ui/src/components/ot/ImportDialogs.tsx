// The imports of the OT inventory (docs/modules/OT_ASSETS.md): a CSV/XLSX file with
// its columns mapped in a preview, Zeek/ICSNPP logs, CSAF advisories.
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileUp } from '@/components/icons';
import { otApi, type AdvisoryImport, type ApplyStats, type Preview, type ZeekStats } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { NativeSelect } from '@/components/ui/native-select';

function FilePick({ id, accept, multiple, onFiles, label }: { id: string; accept: string; multiple?: boolean; onFiles: (f: File[]) => void; label: string }) {
    return (
        <label htmlFor={id} className="flex cursor-pointer flex-col items-center gap-2 rounded-md border border-dashed p-6 text-center text-sm hover:bg-muted/40">
            <FileUp className="size-6 text-muted-foreground" aria-hidden />
            <span>{label}</span>
            <input id={id} type="file" accept={accept} multiple={multiple} className="sr-only"
                onChange={(e) => onFiles(Array.from(e.target.files ?? []))} />
        </label>
    );
}

function Stats({ s }: { s: ApplyStats }) {
    const { t } = useTranslation();
    return (
        <div className="space-y-2 text-sm">
            <p>{t('ota.import.result', { created: s.created, updated: s.updated, unchanged: s.unchanged })}</p>
            {s.conflicts > 0 && <p className="text-amber-700 dark:text-amber-400">{t('ota.import.conflicts', { count: s.conflicts })}</p>}
            {!!s.zones_created && <p>{t('ota.import.zones_created', { count: s.zones_created })}</p>}
            {s.errors && s.errors.length > 0 && (
                <details className="rounded-md border p-2">
                    <summary className="cursor-pointer">{t('ota.import.row_errors', { count: s.errors.length })}</summary>
                    <ul className="mt-2 max-h-40 list-disc overflow-y-auto pl-5 text-xs">
                        {s.errors.map((e, i) => <li key={i}>{t('ota.import.row', { row: e.row })}: {e.error}</li>)}
                    </ul>
                </details>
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
            <DialogContent className="max-h-[92vh] max-w-5xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('ota.import.csv_title')}</DialogTitle>
                    <DialogDescription>{t('ota.import.csv_help')}</DialogDescription>
                </DialogHeader>
                {!preview && <FilePick id="ota-csv" accept=".csv,.txt,.xlsx,.xlsm" label={load.isPending ? t('common.loading') : t('ota.import.pick_csv')}
                    onFiles={(f) => f[0] && load.mutate(f[0])} />}
                {preview && !result && (
                    <div className="space-y-3">
                        <p className="text-sm text-muted-foreground">{t('ota.import.preview', { file: preview.filename, total: preview.total })}</p>
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader>
                                    <TableRow>{preview.headers.map((h, i) => (
                                        <TableHead key={i} className="min-w-36 align-top">
                                            <div className="py-1 text-xs font-semibold">{h || `#${i + 1}`}</div>
                                            <NativeSelect aria-label={t('ota.import.map_column', { column: h || i + 1 })}
                                                className="mb-1 w-full"
                                                value={mapping[String(i)] ?? ''} onChange={(e) => setMapping((m) => ({ ...m, [String(i)]: e.target.value }))}>
                                                <option value="">{t('ota.import.skip')}</option>
                                                {preview.targets.map((x) => <option key={x.key} value={x.key}>{en ? x.en : x.it}</option>)}
                                            </NativeSelect>
                                        </TableHead>
                                    ))}</TableRow>
                                </TableHeader>
                                <TableBody>{preview.rows.slice(0, 10).map((r, i) => (
                                    <TableRow key={i}>{r.map((c, j) => <TableCell key={j} className="max-w-48 truncate text-xs">{c}</TableCell>)}</TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                        <label className="flex items-start gap-2 text-sm">
                            <input type="checkbox" className="mt-1" checked={overwrite} onChange={(e) => setOverwrite(e.target.checked)} />
                            <span>{t('ota.import.overwrite')}<span className="block text-xs text-muted-foreground">{t('ota.import.overwrite_help')}</span></span>
                        </label>
                        {!identifies && <p className="text-sm text-amber-700 dark:text-amber-400">{t('ota.import.need_identity')}</p>}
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
    const { t } = useTranslation();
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
                    <div className="space-y-3">
                        <FilePick id="ota-zeek" accept=".log,.json,.gz,.txt" multiple label={files.length ? t('ota.import.files_picked', { count: files.length }) : t('ota.import.pick_zeek')}
                            onFiles={setFiles} />
                        {files.length > 0 && <ul className="text-xs text-muted-foreground">{files.map((f) => <li key={f.name}>{f.name}</li>)}</ul>}
                        <label className="flex items-start gap-2 text-sm">
                            <input type="checkbox" className="mt-1" checked={pub} onChange={(e) => setPub(e.target.checked)} />
                            <span>{t('ota.import.public')}<span className="block text-xs text-muted-foreground">{t('ota.import.public_help')}</span></span>
                        </label>
                    </div>
                )}
                {result && (
                    <div className="space-y-3">
                        <p className="text-sm">{t('ota.import.zeek_result', { hosts: result.hosts, flows: result.flows })}</p>
                        <Stats s={result} />
                        <Table>
                            <TableHeader><TableRow><TableHead>{t('ota.import.file')}</TableHead><TableHead>{t('ota.import.kind')}</TableHead>
                                <TableHead className="text-right">{t('ota.import.records')}</TableHead><TableHead className="text-right">{t('ota.import.used')}</TableHead></TableRow></TableHeader>
                            <TableBody>{result.files.map((f) => (
                                <TableRow key={f.name}><TableCell className="text-xs">{f.name}</TableCell><TableCell className="text-xs">{f.kind} · {f.format}</TableCell>
                                    <TableCell className="text-right tabular-nums">{f.records}</TableCell><TableCell className="text-right tabular-nums">{f.used}{f.error ? ` · ${f.error}` : ''}</TableCell></TableRow>
                            ))}</TableBody>
                        </Table>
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
                {!result && <FilePick id="ota-csaf" accept=".json" multiple label={files.length ? t('ota.import.files_picked', { count: files.length }) : t('ota.adv.pick')}
                    onFiles={setFiles} />}
                {result && (
                    <div className="space-y-2 text-sm">
                        {result.imported.map((r, i) => (
                            <p key={i}>{r.kind === 'kev' ? t('ota.adv.kev_imported', { count: r.kev }) : t('ota.adv.imported', {
                                id: r.tracking_id, vulns: r.vulnerabilities, matches: r.matches, fresh: r.new_matches,
                            })}{r.updated ? ` · ${t('ota.adv.updated')}` : ''}</p>
                        ))}
                        {result.errors.map((e, i) => <p key={i} className="text-destructive">{e}</p>)}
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
