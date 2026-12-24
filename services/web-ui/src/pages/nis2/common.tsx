// Components the tabs of the NIS2 registers share: fields, the dialog of a
// record, files, the badge of a due day, the legal references.
import { useId, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Trash2, Upload } from '@/components/icons';
import type { Catalog, Day, FileRef, Meta, Ref } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { StatusBadge } from '@/components/ui/status-badge';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import { cn } from '@/lib/utils';
import { daysTo, SELECT, useDay } from './shared';
import { NativeSelect } from '@/components/ui/native-select';

export function Field({ label, help, className, children }: { label: string; help?: ReactNode; className?: string; children: (id: string) => ReactNode }) {
    const id = useId();
    return (
        <div className={cn('space-y-1', className)}>
            <label htmlFor={id} className="text-sm font-medium">{label}</label>
            {children(id)}
            {help && <p className="text-xs text-muted-foreground">{help}</p>}
        </div>
    );
}

export function Check({ label, checked, onChange, disabled }: { label: string; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }) {
    return (
        <label className="flex min-h-9 items-center gap-2 text-sm">
            <input type="checkbox" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />{label}
        </label>
    );
}

export function OwnerSelect({ id, people, value, onChange }: { id: string; people: Meta['people']; value: number | null; onChange: (v: number | null) => void }) {
    const { t } = useTranslation();
    return (
        <NativeSelect id={id} className={SELECT} value={value ?? ''} onChange={(e) => onChange(e.target.value ? Number(e.target.value) : null)}>
            <option value="">{t('nis2reg.no_owner')}</option>
            {people.map((p) => <option key={p.id} value={p.id}>{p.name || p.username}</option>)}
        </NativeSelect>
    );
}

/** The dialog of a record. Who may only read finds the fields disabled. */
export function RecordDialog({ title, description, manager, pending, onClose, onSave, saveLabel, actions, wide, children, after }: {
    title: string; description?: ReactNode; manager: boolean; pending?: boolean; onClose: () => void; onSave: () => void;
    saveLabel?: string; actions?: ReactNode; wide?: boolean; children: ReactNode;
    /** Below the form: versions, reviews, files, each saved on its own. */
    after?: ReactNode;
}) {
    const { t } = useTranslation();
    const form = useId();
    const submit = (e: FormEvent) => { e.preventDefault(); e.stopPropagation(); onSave(); };
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className={wide ? 'max-w-3xl' : 'max-w-xl'}>
                <DialogHeader>
                    <DialogTitle>{title}</DialogTitle>
                    <DialogDescription asChild={typeof description !== 'string'}>{typeof description === 'string' ? description : <div>{description}</div>}</DialogDescription>
                </DialogHeader>
                <form id={form} onSubmit={submit}>
                    <fieldset disabled={!manager} className="space-y-3">{children}</fieldset>
                </form>
                {after}
                <DialogFooter className="gap-2">
                    {manager && actions}
                    <Button type="button" variant="outline" onClick={onClose}>{manager ? t('common.cancel') : t('common.close')}</Button>
                    {manager && <Button type="submit" form={form} disabled={pending}>{saveLabel ?? t('common.save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

export function UploadButton({ label, pending, onFile, accept }: { label: string; pending?: boolean; onFile: (f: File) => void; accept?: string }) {
    const { t } = useTranslation();
    return (
        <label className="inline-flex h-8 cursor-pointer items-center rounded-md border px-3 text-sm focus-within:ring-2 focus-within:ring-ring hover:bg-muted">
            <Upload className="mr-1 size-4" aria-hidden />{pending ? t('common.loading') : label}
            <input type="file" accept={accept} disabled={pending} className="sr-only"
                onChange={(e) => { const f = e.target.files?.[0]; if (f) onFile(f); e.target.value = ''; }} />
        </label>
    );
}

export function FileName({ file, load }: { file: FileRef; load: () => Promise<Blob> }) {
    const { t, i18n } = useTranslation();
    const nf = new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 1 });
    return (
        <span>
            <button type="button" className="font-medium hover:underline"
                onClick={() => void load().then((b) => download(b, file.filename)).catch((e: unknown) => showApiError(e, t('nis2reg.download_failed')))}>{file.filename}</button>
            <span className="ml-2 text-xs text-muted-foreground" title={file.sha256}>{nf.format(file.size / 1024)} kB · {file.uploaded_by} · SHA-256 <code>{file.sha256.slice(0, 12)}…</code></span>
        </span>
    );
}

export function FileList({ files, load, onRemove }: { files: FileRef[]; load: (f: FileRef) => Promise<Blob>; onRemove?: (f: FileRef) => void }) {
    const { t } = useTranslation();
    if (files.length === 0) return <p className="text-sm text-muted-foreground">{t('nis2reg.no_files')}</p>;
    return (
        <ul className="divide-y rounded-md border">
            {files.map((f) => (
                <li key={f.id} className="flex flex-wrap items-center gap-2 p-2 text-sm">
                    <FileName file={f} load={() => load(f)} />
                    {onRemove && <Button type="button" variant="ghost" size="sm" className="ml-auto" aria-label={t('nis2reg.remove_file', { name: f.filename })}
                        onClick={() => onRemove(f)}><Trash2 className="size-4" aria-hidden /></Button>}
                </li>
            ))}
        </ul>
    );
}

/** A due day with how far it is; red when past, amber within 30 days. */
export function DueBadge({ day, overdue }: { day: Day; overdue?: boolean }) {
    const { t } = useTranslation();
    const fmt = useDay();
    if (!day) return <span className="text-sm text-muted-foreground">—</span>;
    const n = daysTo(day);
    if (overdue ?? n < 0) return <span className="whitespace-nowrap text-sm">{fmt(day)} <StatusBadge tone="critical">{t('nis2reg.overdue_days', { count: Math.max(1, -n) })}</StatusBadge></span>;
    if (n >= 0 && n <= 30) return <span className="whitespace-nowrap text-sm">{fmt(day)} <StatusBadge tone="warning">{n === 0 ? t('nis2reg.due_today') : t('nis2reg.due_in', { count: n })}</StatusBadge></span>;
    return <span className="whitespace-nowrap text-sm">{fmt(day)}</span>;
}

/** The legal sources of a record, with what is still to be checked. */
export function Refs({ refs, catalog }: { refs: Ref[]; catalog: Catalog }) {
    const { t } = useTranslation();
    if (refs.length === 0) return null;
    return (
        <ul className="space-y-0.5 text-xs text-muted-foreground">
            {refs.map((r) => {
                const src = catalog.sources.find((s) => s.key === r.source);
                return (
                    <li key={`${r.source}${r.ref}`}>
                        {src?.url ? <a href={src.url} target="_blank" rel="noopener noreferrer" className="underline">{src.title}</a> : src?.title ?? r.source}, {r.ref}
                        {(r.uncertain || src?.uncertain) && <StatusBadge tone="warning" className="ml-1">{t('nis2reg.to_verify')}</StatusBadge>}
                        {r.note && <span> ({r.note})</span>}
                    </li>
                );
            })}
        </ul>
    );
}

export function FilterGroup<K extends string>({ label, value, options, onChange }: { label: string; value: K; options: { key: K; label: string; n?: number }[]; onChange: (k: K) => void }) {
    return (
        <div role="group" aria-label={label} className="inline-flex max-w-full overflow-x-auto rounded-md border p-0.5">
            {options.map((o) => (
                <Button key={o.key} type="button" size="sm" variant={value === o.key ? 'secondary' : 'ghost'} aria-pressed={value === o.key} onClick={() => onChange(o.key)}>
                    {o.label}{o.n !== undefined && <span className="ml-1 tabular-nums text-muted-foreground">{o.n}</span>}
                </Button>
            ))}
        </div>
    );
}
