import { useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { AlertTriangle, CheckCircle2, Download, Loader2, Upload } from '@/components/icons';
import {
    Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';
import { Alert } from '@/components/ui/alert';
import { Field } from '@/components/ui/field';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import {
    Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table';
import { tagsApi, type TagSheetImportResult, type TagSheetProblem, type TagSheetRow } from '@/api/tags';
import { DataTablePagination } from '@/components/ui/data-table';
import { InfoTip } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { driverLabel } from '@/lib/gatewayDrivers';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { cn } from '@/lib/utils';
import { fieldName, refusalText } from './tagFields';

interface Props {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    gatewayId: number;
    driverType?: string;
}

type Step = 'pick' | 'preview';

/**
 * Importing tags: an Excel or CSV sheet, previewed before anything is written.
 *
 * The file goes to the server twice. The first time only to ask what would
 * happen — which rows create a tag, which update one and what changes, which
 * are wrong and why, in the user's language and on the spreadsheet's own line
 * numbers. The second time, when the user agrees, to write it, all or nothing.
 *
 * The declaration-text import is kept, in the second tab, for people pasting
 * from TIA Portal or Codesys.
 */
export default function TagImportDialog({ open, onOpenChange, gatewayId, driverType }: Props) {
    const { t, i18n } = useTranslation();
    const queryClient = useQueryClient();
    const inputRef = useRef<HTMLInputElement>(null);

    const [step, setStep] = useState<Step>('pick');
    const [file, setFile] = useState<File | null>(null);
    const [preview, setPreview] = useState<TagSheetImportResult | null>(null);
    const [busy, setBusy] = useState(false);
    const [onlyProblems, setOnlyProblems] = useState(false);
    const [dragging, setDragging] = useState(false);

    // Declaration text (the old import)
    const [text, setText] = useState('');
    const [historize, setHistorize] = useState(false);
    const [textResult, setTextResult] = useState<{ created: number; updated: number; errors?: string[] } | null>(null);

    const lang = i18n.language?.startsWith('it') ? 'it' : 'en';

    const reset = () => {
        setStep('pick');
        setFile(null);
        setPreview(null);
        setOnlyProblems(false);
        setTextResult(null);
    };

    const close = (v: boolean) => {
        if (!v) reset();
        onOpenChange(v);
    };

    const refreshTags = () => queryClient.invalidateQueries({ queryKey: ['tags'] });

    const analyse = async (f: File) => {
        setFile(f);
        setBusy(true);
        try {
            const res = await tagsApi.importSheet(gatewayId, f, false);
            setPreview(res);
            setOnlyProblems(res.invalid > 0);
            setStep('preview');
        } catch (e) {
            showApiError(e, t('tagImport.read_failed'));
        } finally {
            setBusy(false);
        }
    };

    const apply = async () => {
        if (!file) return;
        setBusy(true);
        try {
            const res = await tagsApi.importSheet(gatewayId, file, true);
            if (res.applied) {
                toast.success(t('tagImport.done', { created: res.created, updated: res.updated }));
                await refreshTags();
                close(false);
            } else {
                // Something changed between the preview and now (another user,
                // another tab). Show the new state instead of pretending.
                setPreview(res);
                toast.warning(t('tagImport.changed_since_preview'));
            }
        } catch (e) {
            showApiError(e, t('tagImport.apply_failed'));
        } finally {
            setBusy(false);
        }
    };

    const download = async (format: 'xlsx' | 'csv') => {
        try {
            const { blob, filename } = await tagsApi.downloadSheet(gatewayId, format, lang, true);
            saveBlob(blob, filename);
        } catch (e) {
            showApiError(e, t('tagImport.template_failed'));
        }
    };

    const importText = async () => {
        setBusy(true);
        setTextResult(null);
        try {
            const res = await tagsApi.importTags(gatewayId, text, historize);
            setTextResult(res);
            if (res.created > 0 || res.updated > 0) {
                await refreshTags();
                toast.success(t('tagImport.done', { created: res.created, updated: res.updated }));
            }
        } catch (e) {
            showApiError(e, t('tagImport.apply_failed'));
        } finally {
            setBusy(false);
        }
    };

    const problemText = (p: TagSheetProblem) => i18n.exists(`tagImport.problem.${p.code}`)
        ? t(`tagImport.problem.${p.code}`, { field: p.field ? fieldName(t, p.field) : '', value: p.value ?? '' })
        : refusalText(t, p);

    const sheetProblems = preview?.problems ?? [];
    const blockingSheet = sheetProblems.some((p) => p.code !== 'unknown_column');
    const rows = (preview?.rows ?? []).filter((r) => !onlyProblems || r.action === 'invalid');
    // A sheet of ten thousand tags is looked at a page at a time.
    const pager = usePagination(rows, 100);
    const toWrite = (preview?.created ?? 0) + (preview?.updated ?? 0);
    const canApply = !!preview && preview.invalid === 0 && !blockingSheet && toWrite > 0;

    const counts = preview ? ([
        ['create', preview.created], ['update', preview.updated], ['unchanged', preview.unchanged], ['invalid', preview.invalid],
    ] as const).filter(([, n]) => n > 0) : [];

    return (
        <Dialog open={open} onOpenChange={close}>
            <DialogContent className={cn('content-start', step === 'preview' ? 'max-w-4xl' : 'max-w-2xl')}>
                <DialogHeader>
                    <DialogTitle>{t('tagImport.title')}</DialogTitle>
                    <DialogDescription>{t('tagImport.subtitle')}</DialogDescription>
                </DialogHeader>

                <Tabs defaultValue="file" className="min-w-0">
                    <TabsList>
                        <TabsTrigger value="file">{t('tagImport.tab_file')}</TabsTrigger>
                        <TabsTrigger value="text">{t('tagImport.tab_text')}</TabsTrigger>
                    </TabsList>

                    <TabsContent value="file" className="space-y-4">
                        {step === 'pick' && (
                            <>
                                <div
                                    role="button"
                                    tabIndex={0}
                                    onClick={() => inputRef.current?.click()}
                                    onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') inputRef.current?.click(); }}
                                    onDragOver={(e) => { e.preventDefault(); setDragging(true); }}
                                    onDragLeave={() => setDragging(false)}
                                    onDrop={(e) => {
                                        e.preventDefault();
                                        setDragging(false);
                                        const f = e.dataTransfer.files?.[0];
                                        if (f) void analyse(f);
                                    }}
                                    className={cn(
                                        'flex cursor-pointer flex-col items-center gap-3 rounded-md border border-dashed border-input px-4 py-10 text-center',
                                        dragging ? 'border-primary bg-primary/8' : 'hover:bg-muted/60',
                                    )}
                                >
                                    {busy ? <Loader2 size={24} className="animate-spin text-muted-foreground" aria-hidden /> : <Upload size={24} className="text-muted-foreground" aria-hidden />}
                                    <div className="space-y-1">
                                        <p className="font-medium">{busy ? t('tagImport.reading') : t('tagImport.drop')}</p>
                                        <p className="text-sm text-muted-foreground">{t('tagImport.drop_hint')}</p>
                                    </div>
                                    <input
                                        ref={inputRef}
                                        type="file"
                                        accept=".xlsx,.csv,.txt,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet,text/csv"
                                        className="hidden"
                                        onChange={(e) => {
                                            const f = e.target.files?.[0];
                                            e.target.value = '';
                                            if (f) void analyse(f);
                                        }}
                                    />
                                </div>

                                <div className="space-y-3 border-t pt-4 text-sm">
                                    <div className="space-y-1">
                                        <h3 className="font-semibold">{t('tagImport.template_title')}</h3>
                                        <p className="text-muted-foreground">{t('tagImport.template_desc', { driver: driverLabel(driverType ?? '') })}</p>
                                    </div>
                                    <div className="flex flex-wrap gap-2">
                                        <Button variant="outline" onClick={() => void download('xlsx')}>
                                            <Download size={16} aria-hidden /> {t('tagImport.template_xlsx')}
                                        </Button>
                                        <Button variant="ghost" onClick={() => void download('csv')}>
                                            <Download size={16} aria-hidden /> {t('tagImport.template_csv')}
                                        </Button>
                                    </div>
                                </div>
                            </>
                        )}

                        {step === 'preview' && preview && (
                            <>
                                <div className="flex flex-wrap items-baseline gap-x-6 gap-y-2 text-sm">
                                    <span className="min-w-0 truncate font-medium">{file?.name}</span>
                                    <ul className="flex flex-wrap gap-x-5 gap-y-1">
                                        {counts.map(([action, n]) => (
                                            <li key={action} className={action === 'invalid' ? 'font-medium text-status-critical' : action === 'unchanged' ? 'text-muted-foreground' : ''}>
                                                {t(`tagImport.count_${action}`, { count: n })}
                                            </li>
                                        ))}
                                    </ul>
                                </div>

                                {sheetProblems.length > 0 && (
                                    <Alert variant={blockingSheet ? 'destructive' : 'warning'}>
                                        <AlertTriangle aria-hidden />
                                        <ul className="space-y-1">{sheetProblems.map((p, i) => <li key={i}>{problemText(p)}</li>)}</ul>
                                    </Alert>
                                )}

                                {preview.invalid > 0 ? (
                                    <Alert variant="destructive"><AlertTriangle aria-hidden /><p>{t('tagImport.fix_first', { count: preview.invalid })}</p></Alert>
                                ) : !blockingSheet && toWrite === 0 ? (
                                    <p className="text-sm text-muted-foreground">{t('tagImport.nothing_to_do')}</p>
                                ) : null}

                                {preview.rows.length > 0 && (
                                    <>
                                        {preview.invalid > 0 && (
                                            <div className="flex items-center gap-3">
                                                <Switch id="only-problems" checked={onlyProblems} onCheckedChange={setOnlyProblems} />
                                                <Label htmlFor="only-problems">{t('tagImport.only_problems')}</Label>
                                            </div>
                                        )}
                                        <div className="sm:overflow-hidden sm:rounded-md sm:border">
                                            <Table>
                                                <TableHeader>
                                                    <TableRow>
                                                        <TableHead className="w-16 text-right">{t('tagImport.col_line')}</TableHead>
                                                        <TableHead>{fieldName(t, 'alias')}</TableHead>
                                                        <TableHead>{fieldName(t, 'code')}</TableHead>
                                                        <TableHead className="w-20">{fieldName(t, 'data_type')}</TableHead>
                                                        <TableHead className="w-28">{t('tagImport.col_action')}</TableHead>
                                                        <TableHead>{t('tagImport.col_detail')}</TableHead>
                                                    </TableRow>
                                                </TableHeader>
                                                <TableBody>
                                                    {pager.visible.map((r) => (
                                                        <PreviewRow key={r.line} row={r} problemText={problemText} />
                                                    ))}
                                                </TableBody>
                                            </Table>
                                        </div>
                                        <DataTablePagination {...pager} />
                                    </>
                                )}

                                <DialogFooter>
                                    <Button variant="outline" onClick={reset} disabled={busy}>{t('tagImport.other_file')}</Button>
                                    <Button onClick={() => void apply()} disabled={!canApply || busy}>
                                        {busy && <Loader2 size={16} className="animate-spin" aria-hidden />}
                                        {t('tagImport.apply', { count: toWrite })}
                                    </Button>
                                </DialogFooter>
                            </>
                        )}
                    </TabsContent>

                    <TabsContent value="text" className="space-y-4">
                        <Field htmlFor="import-text"
                            label={<span className="font-normal">{t('tagImport.text_desc')} <code className="font-mono text-xs">Alias : DataType AT Address;</code></span>}
                            action={<InfoTip label={t('tagImport.accepted_types')}>{t('tagImport.text_types')}</InfoTip>}>
                            <Textarea id="import-text"
                                className="h-56 font-mono text-xs"
                                placeholder={driverType === 'S7'
                                    ? 'Totalizzatore_1 : BOOL AT DB1.DBX0.0;\nPortata_Misuratore : INT AT DB1.DBW2;\nHMI_PortataTotale : REAL AT DB1.DBD8;'
                                    : 'HMI_CFG_HBeg_1 : DINT AT 42095;\nHMI_PortataTotEM1 : REAL AT 42131;\nDO_Valvola_1 : BOOL AT 00001;'}
                                value={text}
                                onChange={(e) => setText(e.target.value)}
                            />
                        </Field>
                        <div className="flex items-center gap-3">
                            <Switch id="historize-text" checked={historize} onCheckedChange={setHistorize} />
                            <Label htmlFor="historize-text">{t('tagImport.text_historize')}</Label>
                        </div>
                        {textResult && (textResult.errors?.length ? (
                            <Alert variant="destructive">
                                <AlertTriangle aria-hidden />
                                <div>
                                    <p className="font-medium">{t('tagImport.text_nothing')}</p>
                                    <ul className="mt-1 max-h-32 list-inside list-disc overflow-auto">
                                        {textResult.errors.map((err, i) => <li key={i}>{err}</li>)}
                                    </ul>
                                </div>
                            </Alert>
                        ) : (
                            <Alert variant="success">
                                <CheckCircle2 aria-hidden />
                                <p>{t('tagImport.done', { created: textResult.created, updated: textResult.updated })}</p>
                            </Alert>
                        ))}
                        <DialogFooter>
                            <Button variant="outline" onClick={() => close(false)}>{t('common.cancel')}</Button>
                            <Button onClick={() => void importText()} disabled={busy || !text.trim()}>
                                {busy ? t('tagImport.importing') : t('common.import')}
                            </Button>
                        </DialogFooter>
                    </TabsContent>
                </Tabs>
            </DialogContent>
        </Dialog>
    );
}

function PreviewRow({ row, problemText }: { row: TagSheetRow; problemText: (p: TagSheetProblem) => string }) {
    const { t } = useTranslation();
    const none = <span className="text-muted-foreground">–</span>;
    return (
        <TableRow>
            <TableCell className="text-right text-muted-foreground">{row.line}</TableCell>
            <TableCell className="font-medium">{row.alias || none}</TableCell>
            <TableCell className="wrap-anywhere min-w-24 font-mono text-xs">{row.address || none}</TableCell>
            <TableCell className="text-xs">{row.data_type || none}</TableCell>
            <TableCell className={cn(row.action === 'invalid' ? 'font-medium text-status-critical' : row.action === 'unchanged' ? 'text-muted-foreground' : '')}>
                {t(`tagImport.action.${row.action}`)}
            </TableCell>
            <TableCell className="text-xs">
                {row.problems?.length
                    ? <div className="space-y-0.5">{row.problems.map((p, i) => <div key={i} className="text-status-critical">{problemText(p)}</div>)}</div>
                    : row.changes?.length
                        ? t('tagImport.changes', { fields: row.changes.map((c) => fieldName(t, c)).join(', ') })
                        : null}
            </TableCell>
        </TableRow>
    );
}
