// Components the tabs of the NIS2 registers share: fields, the dialog of a
// record, files, a due day, the legal references.
import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Trash2, Upload, type IconType } from '@/components/icons';
import type { Catalog, Day, FileRef, Meta, Ref } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field as FormField } from '@/components/ui/field';
import { FilterChip, SearchInput } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { NativeSelect } from '@/components/ui/native-select';
import { showApiError } from '@/lib/api-error-handler';
import { formatBytes } from '@/lib/format';
import { download } from '@/lib/otAssets';
import { cn } from '@/lib/utils';
import { daysTo, useAskDelete, useDay } from './shared';

/** What is not there: a grey dash. */
export const None = () => <span className="text-muted-foreground">–</span>;

export function Field({ label, help, wide, className, children }: { label: string; help?: ReactNode; wide?: boolean; className?: string; children: (id: string) => ReactNode }) {
    const id = useId();
    return <FormField label={label} htmlFor={id} hint={help} className={cn(wide && 'sm:col-span-2', className)}>{children(id)}</FormField>;
}

/** Fields that belong together: two columns, a heading when there is more than one group. */
export function FieldGroup({ title, help, children }: { title?: string; help?: ReactNode; children: ReactNode }) {
    return (
        <section className="grid gap-4 border-t pt-5 first:border-t-0 first:pt-0 sm:grid-cols-2">
            {title && <div className="space-y-1 sm:col-span-2"><h3 className="text-sm font-semibold">{title}</h3>{help && <p className="text-xs text-muted-foreground">{help}</p>}</div>}
            {children}
        </section>
    );
}

export function Check({ label, checked, onChange, className }: { label: string; checked: boolean; onChange: (v: boolean) => void; className?: string }) {
    return (
        <label className={cn('flex min-h-9 items-center gap-2 text-sm max-sm:min-h-11', className)}>
            <Checkbox checked={checked} onCheckedChange={onChange} className="shrink-0" />{label}
        </label>
    );
}

export function OwnerSelect({ id, people, value, onChange }: { id: string; people: Meta['people']; value: number | null; onChange: (v: number | null) => void }) {
    const { t } = useTranslation();
    return (
        <NativeSelect id={id} className="w-full" value={value ?? ''} onChange={(e) => onChange(e.target.value ? Number(e.target.value) : null)}>
            <option value="">{t('nis2reg.no_owner')}</option>
            {people.map((p) => <option key={p.id} value={p.id}>{p.name || p.username}</option>)}
        </NativeSelect>
    );
}

export function OwnerName({ name }: { name: string }) {
    const { t } = useTranslation();
    return name ? <>{name}</> : <span className="whitespace-nowrap text-muted-foreground">{t('nis2reg.unassigned')}</span>;
}

/** Several of a list, ticked one by one; searchable when long. */
export function PickList({ label, options, value, onChange, empty }: {
    label: string; options: { id: number; name: string }[]; value: number[]; onChange: (ids: number[]) => void; empty?: string;
}) {
    const { t } = useTranslation();
    const [q, setQ] = useState('');
    const shown = options.filter((o) => o.name.toLowerCase().includes(q.trim().toLowerCase()));
    return (
        <div role="group" aria-label={label} className="grid gap-1.5 sm:col-span-2">
            <div className="flex items-baseline justify-between gap-3 text-sm font-medium">{label}
                {value.length > 0 && <span className="text-xs font-normal text-muted-foreground">{t('nis2reg.picked', { count: value.length })}</span>}</div>
            {options.length === 0 ? <p className="text-xs text-muted-foreground">{empty}</p> : <>
                {options.length > 8 && <SearchInput value={q} onValueChange={setQ} placeholder={t('nis2reg.search')} className="sm:w-full"
                    onKeyDown={(e: KeyboardEvent) => { if (e.key === 'Enter') e.preventDefault(); }} />}
                <div className="grid max-h-44 gap-x-4 overflow-y-auto rounded-md border px-3 py-1 sm:grid-cols-2">
                    {shown.map((o) => <Check key={o.id} label={o.name} checked={value.includes(o.id)} onChange={(v) => onChange(v ? [...value, o.id] : value.filter((x) => x !== o.id))} />)}
                    {shown.length === 0 && <p className="py-2 text-sm text-muted-foreground">{t('nis2reg.none_match')}</p>}
                </div>
            </>}
        </div>
    );
}

/** The dialog of a record. Who may only read finds the fields disabled. */
export function RecordDialog({ title, description, manager, pending, onClose, onSave, saveLabel, actions, wide, before, children, after, inlineForm }: {
    title: string; description?: ReactNode; manager: boolean; pending?: boolean; onClose: () => void; onSave: () => void;
    saveLabel?: string; actions?: ReactNode; wide?: boolean; children: ReactNode;
    /** Versions, reviews, files, each saved on its own: above or below the form. */
    before?: ReactNode; after?: ReactNode;
    /** One of those has its own form open: the dialog's Save waits, or it would throw that away. */
    inlineForm?: boolean;
}) {
    const { t } = useTranslation();
    const form = useId();
    const submit = (e: FormEvent) => { e.preventDefault(); e.stopPropagation(); onSave(); };
    return (
        <Dialog open onOpenChange={(v) => { if (!v) onClose(); }}>
            <DialogContent className={cn('gap-5', wide ? 'max-w-3xl' : 'max-w-xl')}>
                <DialogHeader>
                    <DialogTitle>{title}</DialogTitle>
                    <DialogDescription asChild={typeof description !== 'string'}>{typeof description === 'string' ? description : <div>{description}</div>}</DialogDescription>
                </DialogHeader>
                {before && <div className="border-b pb-5">{before}</div>}
                <form id={form} onSubmit={submit}>
                    <fieldset disabled={!manager} className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-5">{children}</fieldset>
                </form>
                {after && <div className="border-t pt-5">{after}</div>}
                <DialogFooter>
                    {manager && !inlineForm && actions}
                    <Button type="button" variant="outline" onClick={onClose}>{manager && !inlineForm ? t('common.cancel') : t('common.close')}</Button>
                    {manager && !inlineForm && <Button type="submit" form={form} disabled={pending}>{saveLabel ?? t('common.save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** In the footer of a record, away from Save. */
export function DeleteButton({ onClick }: { onClick: () => void }) {
    const { t } = useTranslation();
    return <Button type="button" variant="ghost" className="text-destructive hover:text-destructive sm:mr-auto" onClick={onClick}>{t('common.delete')}</Button>;
}

/** The heading of a list inside a record, with what adds to it. */
export function ListHeading({ title, children }: { title: string; children?: ReactNode }) {
    return <div className="flex min-h-8 flex-wrap items-center justify-between gap-2"><h3 className="text-sm font-semibold">{title}</h3>{children}</div>;
}

/** A form inside a record, saved on its own. */
export function InlineForm({ label, pending, saveLabel, onSave, onClose, children }: { label: string; pending: boolean; saveLabel?: string; onSave: () => void; onClose: () => void; children: ReactNode }) {
    const { t } = useTranslation();
    const form = useRef<HTMLFormElement>(null);
    // The button that opened it is gone: the keyboard goes on from the first field.
    useEffect(() => { form.current?.querySelector<HTMLElement>('input, select, textarea')?.focus(); }, []);
    return (
        <form ref={form} aria-label={label} className="grid gap-4 border-l-2 border-primary py-1 pl-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); onSave(); }}>
            {children}
            <div className="flex justify-end gap-2 sm:col-span-2">
                <Button type="button" size="sm" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button type="submit" size="sm" disabled={pending}>{saveLabel ?? t('common.save')}</Button>
            </div>
        </form>
    );
}

export function UploadButton({ label, pending, onFile, accept }: { label: string; pending?: boolean; onFile: (f: File) => void; accept?: string }) {
    const { t } = useTranslation();
    const picker = useRef<HTMLInputElement>(null);
    return (<>
        <Button type="button" variant="outline" size="sm" disabled={pending} onClick={() => picker.current?.click()}><Upload className="size-4" aria-hidden />{pending ? t('nis2reg.uploading') : label}</Button>
        <input ref={picker} type="file" accept={accept} hidden aria-label={label} onChange={(e) => { const f = e.target.files?.[0]; if (f) onFile(f); e.target.value = ''; }} />
    </>);
}

export function FileName({ file, load }: { file: FileRef; load: () => Promise<Blob> }) {
    const { t } = useTranslation();
    return (
        <span className="flex min-w-0 flex-wrap items-baseline gap-x-3">
            <button type="button" className="break-all text-left font-medium text-primary underline-offset-4 hover:underline"
                onClick={() => void load().then((b) => download(b, file.filename)).catch((e: unknown) => showApiError(e, t('nis2reg.download_failed')))}>{file.filename}</button>
            <span className="text-xs text-muted-foreground">{formatBytes(file.size)}, {file.uploaded_by}</span>
            <span className="font-mono text-xs text-muted-foreground" title={`SHA-256 ${file.sha256}`}>{file.sha256.slice(0, 12)}</span>
        </span>
    );
}

/** The files of a record: the heading with the button to add one, and the list. */
export function FileList({ title, files, load, onAdd, adding, onRemove }: {
    title: string; files: FileRef[]; load: (f: FileRef) => Promise<Blob>; onAdd?: (f: File) => void; adding?: boolean; onRemove?: (f: FileRef) => void;
}) {
    const { t } = useTranslation();
    const askDelete = useAskDelete();
    return (
        <section className="space-y-2">
            <ListHeading title={title}>{onAdd && <UploadButton label={t('nis2reg.add_file')} pending={adding} onFile={onAdd} />}</ListHeading>
            {files.length === 0 ? <p className="text-sm text-muted-foreground">{t('nis2reg.no_files')}</p> : (
                <ul className="divide-y border-t">
                    {files.map((f) => (
                        <li key={f.id} className="flex min-h-11 items-center justify-between gap-2 py-1 text-sm">
                            <FileName file={f} load={() => load(f)} />
                            {onRemove && <IconButton icon={Trash2} size="sm" label={t('nis2reg.remove_file', { name: f.filename })} onClick={() => void askDelete(t('nis2reg.delete_ask', { name: f.filename }), () => onRemove(f))} />}
                        </li>
                    ))}
                </ul>
            )}
            {onAdd && <p className="text-xs text-muted-foreground">{t('nis2reg.files_help')}</p>}
        </section>
    );
}

/** A due day and, under it, how far it is: red when past, amber within 30 days. A settled one is just a day. */
export function DueDay({ day, overdue, settled, late, note }: { day: Day; overdue?: boolean; settled?: boolean; late?: (count: number) => string; note?: string }) {
    const { t } = useTranslation();
    const fmt = useDay();
    if (!day) return <None />;
    const n = daysTo(day);
    const past = !settled && (overdue ?? n < 0);
    const near = !settled && !past && n >= 0 && n <= 30;
    const count = Math.max(1, -n);
    return (
        <div className="whitespace-nowrap">
            <div>{fmt(day)}</div>
            {past ? <div className="text-xs font-medium text-status-critical">{late ? late(count) : t('nis2reg.overdue_days', { count })}</div>
                : near ? <div className="text-xs font-medium text-status-warning">{n === 0 ? t('nis2reg.due_today') : t('nis2reg.due_in', { count: n })}</div>
                : note && <div className="text-xs text-muted-foreground">{note}</div>}
        </div>
    );
}

/** The legal sources of a record, with what is still to be checked. */
export function Refs({ refs, catalog }: { refs: Ref[]; catalog: Catalog }) {
    const { t } = useTranslation();
    return (<>
        {refs.map((r) => {
            const src = catalog.sources.find((s) => s.key === r.source);
            const unsure = r.uncertain || src?.uncertain;
            const aside = [unsure && t('nis2reg.to_verify'), r.note].filter(Boolean).join(': ');
            return (
                <span key={`${r.source}${r.ref}`} className="block text-xs text-muted-foreground">
                    {src?.url ? <a href={src.url} target="_blank" rel="noopener noreferrer" className="underline underline-offset-2 hover:text-foreground">{src.title}</a> : src?.title ?? r.source}, {r.ref}{aside && ` (${aside})`}
                </span>
            );
        })}
    </>);
}

/** Narrows a register to one kind of row; pressed again it goes back to all. Only the kinds that have rows are shown. */
export function FilterChips<K extends string>({ label, value, base, options, onChange }: { label: string; value: K; base: K; options: { key: K; label: string; n: number }[]; onChange: (k: K) => void }) {
    const shown = options.filter((o) => o.n > 0 || o.key === value);
    if (shown.length === 0) return null;
    return (
        <div role="group" aria-label={label} className="flex flex-wrap gap-2">
            {shown.map((o) => <FilterChip key={o.key} pressed={value === o.key} count={o.n} onPressedChange={(v) => onChange(v ? o.key : base)}>{o.label}</FilterChip>)}
        </div>
    );
}

/** The box of a register: its table, or why it is empty and how to start. */
export function Register({ icon, empty, filtered, onClear, title, help, action, children }: {
    icon: IconType; empty: boolean; filtered: boolean; onClear: () => void; title: string; help?: string; action?: ReactNode; children: ReactNode;
}) {
    const { t } = useTranslation();
    return (
        <div className="overflow-hidden rounded-lg border bg-card">
            {!empty ? children : filtered
                ? <EmptyState icon={icon} title={t('nis2reg.none_match')} action={<Button variant="outline" onClick={onClear}>{t('nis2reg.clear_filters')}</Button>} />
                : <EmptyState icon={icon} title={title} description={help} action={action} />}
        </div>
    );
}

/** The name of a record in its row: opens it with the keyboard too. */
export function RowTitle({ onOpen, sub, children }: { onOpen: () => void; sub?: ReactNode; children: ReactNode }) {
    return (
        <div className="min-w-0">
            <button type="button" className="text-left font-medium hover:underline max-sm:text-right" onClick={(e) => { e.stopPropagation(); onOpen(); }}>{children}</button>
            {sub && <div className="line-clamp-2 text-xs text-muted-foreground">{sub}</div>}
        </div>
    );
}
