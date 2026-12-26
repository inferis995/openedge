import { useState } from 'react';
import axios from 'axios';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { tagsApi } from '@/api/tags';
import { Plus, X } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { FormError } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { formatApiError } from '@/lib/api-error-handler';
import type { Tag, TagFields } from '@/types';
import {
    concerns, fieldName, fieldText, NEW_TAG, refusalOf, refusalText, TAG_FIELDS, tagField, valueProblem, type FieldName, type TagField,
} from '../tagFields';
import { TagFieldInput } from './TagFieldInput';

const GROUPS: TagField['group'][] = ['reading', 'conversion', 'display', 'history', 'writing'];
const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
/** How many of the present values are named under a field. */
const NAMED = 3;

/** The values a field has now in these tags, the most common first. */
function present(tags: Tag[], name: FieldName): { value: TagFields[FieldName]; count: number }[] {
    const seen = new Map<string, { value: TagFields[FieldName]; count: number }>();
    for (const tag of tags) {
        const key = JSON.stringify(tag[name] ?? null);
        const e = seen.get(key) ?? { value: tag[name] ?? NEW_TAG[name], count: 0 };
        e.count++;
        seen.set(key, e);
    }
    return [...seen.values()].sort((a, b) => b.count - a.count);
}

/** The same settings for many tags: the fields to change are picked one by one, and seen again before they are saved. */
export function TagBulkDialog({ tags, onClose, onDone, onGone }: {
    tags: Tag[]; onClose: () => void; onDone: () => void;
    /** Tags that somebody else has deleted meanwhile. */
    onGone: (ids: number[]) => void;
}) {
    const { t } = useTranslation();
    const [set, setSet] = useState<Partial<TagFields>>({});
    const [reviewing, setReviewing] = useState(false);
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    const names = Object.keys(set) as FieldName[];
    const chosen = names.map((n) => tagField(n)!);
    const units = new Set(tags.map((tag) => tag.eu_unit));
    const unit = set.eu_unit ?? (units.size === 1 ? [...units][0] : undefined);
    const problems = Object.fromEntries(chosen.flatMap((f) => {
        const p = valueProblem(f, set[f.name]);
        return p ? [[f.name, p]] : [];
    }));
    const concerned = tags.filter((tag) => chosen.every((f) => concerns(f, tag.data_type)));
    const changing = concerned.filter((tag) => names.some((n) => !same(tag[n], set[n])));
    const leftOut = tags.length - concerned.length;
    // A field no chosen tag has is not offered.
    const offered = TAG_FIELDS.filter((f) => !names.includes(f.name) && tags.some((tag) => concerns(f, tag.data_type)));

    const add = (name: FieldName) => {
        const having = tags.filter((tag) => concerns(tagField(name)!, tag.data_type));
        setSet((s) => ({ ...s, [name]: present(having, name)[0].value }));
    };
    const drop = (name: FieldName) => setSet((s) => Object.fromEntries(Object.entries(s).filter(([n]) => n !== name)));
    const nowText = (name: FieldName) => {
        const values = present(tags.filter((tag) => concerns(tagField(name)!, tag.data_type)), name);
        if (values.length === 1) return t('tagBulk.now', { values: fieldText(t, name, values[0].value, unit) });
        const named = values.slice(0, NAMED).map((v) => t('tagBulk.now_in', { value: fieldText(t, name, v.value, unit), count: v.count }));
        return t('tagBulk.now', { values: [...named, ...(values.length > NAMED ? [t('tagBulk.now_more')] : [])].join(', ') });
    };
    const apply = async () => {
        setBusy(true);
        setError('');
        try {
            const { updated } = await tagsApi.updateMany(changing.map((tag) => tag.id), set);
            toast.success(t('tagBulk.done', { count: updated }));
            onDone();
            onClose();
        } catch (err) {
            const missing = axios.isAxiosError<{ missing?: number[] }>(err) ? err.response?.data?.missing : undefined;
            if (missing) {
                onGone(missing);
                setError(t('tagBulk.gone', { count: missing.length }));
                return;
            }
            const refusal = refusalOf(err);
            const { message } = formatApiError(err);
            // The server's sentence starts with the name of the tag it is about.
            const name = tags.find((tag) => message.startsWith(`${tag.alias}: `))?.alias;
            const why = refusal && refusalText(t, { ...refusal, value: name ? message.slice(name.length + 2) : message });
            setError(why ? [name, why].filter(Boolean).join(', ') : message);
        } finally {
            setBusy(false);
        }
    };

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="max-w-xl content-start outline-none" onOpenAutoFocus={(e) => { e.preventDefault(); (e.currentTarget as HTMLElement).focus(); }}>
                <DialogHeader>
                    <DialogTitle>{t(reviewing ? 'tagBulk.review_title' : 'tagBulk.title', { count: tags.length })}</DialogTitle>
                    <DialogDescription>{t(reviewing ? 'tagBulk.all_or_none' : 'tagBulk.subtitle')}</DialogDescription>
                </DialogHeader>
                {reviewing ? (
                    <>
                        {/* On a phone the box around a table goes: this one, not the dialog. */}
                        <div className="rounded-md border">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('tagBulk.col_field')}</TableHead>
                                        <TableHead>{t('tagBulk.col_after')}</TableHead>
                                        <TableHead className="text-right">{t('tagBulk.col_changes')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {names.map((n) => (
                                        <TableRow key={n}>
                                            <TableCell>{fieldName(t, n)}</TableCell>
                                            <TableCell className="font-medium wrap-anywhere">{fieldText(t, n, set[n], unit)}</TableCell>
                                            <TableCell className="text-right">{concerned.filter((tag) => !same(tag[n], set[n])).length}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        {leftOut > 0 && <p className="text-sm text-muted-foreground">{concerned.length === 0 ? t('tagBulk.nobody') : t('tagBulk.left_out', { count: leftOut })}</p>}
                        {concerned.length > 0 && changing.length === 0 && <p className="text-sm text-muted-foreground">{t('tagBulk.nothing')}</p>}
                        <FormError>{error && `${t('tagBulk.failed')}: ${error}`}</FormError>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => { setReviewing(false); setError(''); }} disabled={busy}>{t('tagBulk.back')}</Button>
                            <Button onClick={() => void apply()} disabled={busy || changing.length === 0}>{busy ? t('tagBulk.changing') : t('tagBulk.apply', { count: changing.length })}</Button>
                        </DialogFooter>
                    </>
                ) : (
                    <>
                        {names.length > 0 && (
                            <ul className="divide-y">
                                {names.map((n) => (
                                    <li key={n} className="flex items-start gap-2 py-3 first:pt-0">
                                        <TagFieldInput className="min-w-0 flex-1" id={`bulk-${n}`} name={n} value={set[n]!} unit={unit} problem={problems[n]} hint={nowText(n)}
                                            onValueChange={(v) => setSet((s) => ({ ...s, [n]: v }))} />
                                        <IconButton size="sm" icon={X} label={t('tagBulk.remove_field', { field: fieldName(t, n) })} className="mt-6" onClick={() => drop(n)} />
                                    </li>
                                ))}
                            </ul>
                        )}
                        {offered.length > 0 && (
                            <DropdownMenu>
                                <DropdownMenuTrigger asChild>
                                    <Button variant="outline" className="justify-self-start"><Plus size={16} aria-hidden /> {t('tagBulk.add_field')}</Button>
                                </DropdownMenuTrigger>
                                <DropdownMenuContent align="start" className="max-h-[min(24rem,var(--radix-dropdown-menu-content-available-height))] min-w-64 overflow-y-auto">
                                    {GROUPS.map((g) => {
                                        const fields = offered.filter((f) => f.group === g);
                                        return fields.length > 0 && (
                                            <DropdownMenuGroup key={g}>
                                                <DropdownMenuLabel>{t(`tags.groups.${g}`)}</DropdownMenuLabel>
                                                {fields.map((f) => <DropdownMenuItem key={f.name} onSelect={() => add(f.name)}>{fieldName(t, f.name)}</DropdownMenuItem>)}
                                            </DropdownMenuGroup>
                                        );
                                    })}
                                </DropdownMenuContent>
                            </DropdownMenu>
                        )}
                        <DialogFooter>
                            <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                            <Button onClick={() => setReviewing(true)} disabled={names.length === 0 || Object.keys(problems).length > 0}>{t('tagBulk.review')}</Button>
                        </DialogFooter>
                    </>
                )}
            </DialogContent>
        </Dialog>
    );
}
