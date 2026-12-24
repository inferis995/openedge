import { useRef, useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, Upload } from '@/components/icons';
import { customFieldsApi, type CustomEntity, type CustomQuery, type ImportResult } from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { showApiError } from '@/lib/api-error-handler';

/**
 * Export and import of a list's custom values as CSV (";", Excel's): the
 * export takes the list's filters; the import (administrators) sets the
 * values of the records its first column names and reports line by line.
 */
export function CustomCsvButtons({ entity, query, canImport, onImported }: {
    entity: CustomEntity;
    query?: CustomQuery;
    canImport: boolean;
    onImported?: () => void;
}) {
    const { t, i18n } = useTranslation();
    const file = useRef<HTMLInputElement>(null);
    const [result, setResult] = useState<ImportResult | null>(null);
    const exp = useMutation({
        mutationFn: () => customFieldsApi.exportCsv(entity, i18n.language.startsWith('en') ? 'en' : 'it', query),
        onSuccess: (blob) => {
            const url = URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = `${entity.replace(/_/g, '-')}-${new Date().toISOString().slice(0, 10)}.csv`;
            a.click();
            URL.revokeObjectURL(url);
        },
        onError: (e) => showApiError(e, t('customFields.csv.export_failed')),
    });
    const imp = useMutation({
        mutationFn: (f: File) => customFieldsApi.importCsv(entity, f),
        onSuccess: (r) => {
            setResult(r);
            onImported?.();
        },
        onError: (e) => showApiError(e, t('customFields.csv.import_failed')),
    });
    return (
        <>
            <Button variant="outline" size="sm" className="gap-2" disabled={exp.isPending} onClick={() => exp.mutate()}>
                <Download className="size-4" aria-hidden /> {t('customFields.csv.export')}
            </Button>
            {canImport && (
                <>
                    <Button variant="outline" size="sm" className="gap-2" disabled={imp.isPending} onClick={() => file.current?.click()}>
                        <Upload className="size-4" aria-hidden /> {imp.isPending ? t('customFields.csv.importing') : t('customFields.csv.import')}
                    </Button>
                    <input ref={file} type="file" accept=".csv,text/csv" className="hidden" aria-hidden tabIndex={-1}
                        onChange={(e) => {
                            const f = e.target.files?.[0];
                            if (f) imp.mutate(f);
                            e.target.value = '';
                        }} />
                </>
            )}
            <Dialog open={!!result} onOpenChange={(v) => { if (!v) setResult(null); }}>
                <DialogContent className="max-w-lg">
                    <DialogHeader>
                        <DialogTitle>{t('customFields.csv.result_title')}</DialogTitle>
                        <DialogDescription>
                            {t('customFields.csv.result', { updated: result?.updated ?? 0, created: result?.created ?? 0, skipped: result?.skipped ?? 0 })}
                        </DialogDescription>
                    </DialogHeader>
                    {result && result.errors.length > 0 && (
                        <div className="max-h-72 overflow-y-auto rounded-md border">
                            <ul className="divide-y text-sm">
                                {result.errors.map((e, i) => (
                                    <li key={i} className="px-3 py-2">
                                        <span className="font-medium">{t('customFields.csv.line', { n: e.line })}</span>
                                        {e.record && <span className="text-muted-foreground"> · {e.record}</span>}
                                        <div className="text-status-critical">
                                            {e.fields?.length ? e.fields.map((f) => `${f.label || f.key}: ${f.message}`).join('; ') : e.error}
                                        </div>
                                    </li>
                                ))}
                            </ul>
                        </div>
                    )}
                    <DialogFooter><Button onClick={() => setResult(null)}>{t('common.close')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}
