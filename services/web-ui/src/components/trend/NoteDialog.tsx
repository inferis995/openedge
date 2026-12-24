import { useState, type FormEvent } from 'react';
import { useMutation } from '@tanstack/react-query';
import { toast } from 'sonner';
import { useTranslation } from 'react-i18next';
import { historyApi, type TrendNote } from '@/api/history';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { confirmAction } from '@/lib/confirm';
import { fromWall, toWall } from '@/lib/trendPeriod';
import { zoneOf } from '@/lib/trendFormat';

export interface NoteDraft { note?: TrendNote; start: number; end: number | null; tagId: number | null }

const two = (n: number) => String(n).padStart(2, '0');
/** An instant on the plant's clock, as a datetime field wants it. */
export function toField(ms: number, tz: string): string {
    const w = toWall(ms, tz);
    return `${w.year}-${two(w.month)}-${two(w.day)}T${two(w.hour)}:${two(w.minute)}:${two(w.second)}`;
}
export function fromField(s: string, tz: string): number | null {
    const m = /^(\d{4,})-(\d\d)-(\d\d)T(\d\d):(\d\d)(?::(\d\d))?/.exec(s);
    if (!m) return null;
    const [year, month, day, hour, minute, second] = m.slice(1).map(x => Number(x ?? 0));
    return fromWall({ year, month, day, hour, minute, second }, tz);
}

const LONGEST = 2000;

/** Writes what happened at an instant or over a period; also the place to change it and to take it away. */
export function NoteDialog({ draft, tz, pens, onClose, onSaved }: {
    draft: NoteDraft;
    tz: string;
    pens: { id: number; label: string }[];
    onClose: () => void;
    onSaved: () => void;
}) {
    const { t, i18n } = useTranslation();
    const [text, setText] = useState(draft.note?.body ?? '');
    const [start, setStart] = useState(toField(draft.start, tz));
    const [end, setEnd] = useState(draft.end === null ? '' : toField(draft.end, tz));
    const [tag, setTag] = useState(draft.tagId === null ? '' : String(draft.tagId));
    const [problem, setProblem] = useState<string | null>(null);
    const saving = useMutation({
        mutationFn: async (n: Parameters<typeof historyApi.notes.create>[0]) => {
            if (draft.note) await historyApi.notes.update(draft.note.id, n);
            else await historyApi.notes.create(n);
        },
        onSuccess: () => { toast.success(t('trendPage.note_saved')); onSaved(); onClose(); },
        onError: () => setProblem(t('trendPage.note_failed')),
    });
    const removing = useMutation({
        mutationFn: (id: number) => historyApi.notes.remove(id),
        onSuccess: () => { toast.success(t('trendPage.note_deleted')); onSaved(); onClose(); },
        onError: () => setProblem(t('trendPage.note_delete_failed')),
    });
    const submit = (e: FormEvent) => {
        e.preventDefault();
        // Untouched, an instant keeps its milliseconds, which the field does not show.
        const from = start === toField(draft.start, tz) ? draft.start : fromField(start, tz);
        const to = !end ? null : draft.end !== null && end === toField(draft.end, tz) ? draft.end : fromField(end, tz);
        if (from === null) setProblem(t('trendPage.note_no_start'));
        else if (to !== null && to <= from) setProblem(t('trendPage.note_order'));
        else if (!text.trim()) setProblem(t('trendPage.note_no_text'));
        else saving.mutate({ tag_id: tag ? Number(tag) : null, start: from, end: to, body: text.trim() });
    };
    const remove = async () => {
        if (!draft.note || !(await confirmAction({ title: t('trendPage.note_delete_title'), confirmLabel: t('trendPage.note_delete'), destructive: true }))) return;
        removing.mutate(draft.note.id);
    };
    const known = draft.tagId === null || pens.some(p => p.id === draft.tagId);
    return (
        <Dialog open onOpenChange={o => { if (!o) onClose(); }}>
            <DialogContent className="sm:max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t(draft.note ? 'trendPage.note_edit' : 'trendPage.note_add')}</DialogTitle>
                    <DialogDescription>{t('trendPage.note_hint', { zone: `${tz}, ${zoneOf(draft.start, tz, i18n.language)}` })}</DialogDescription>
                </DialogHeader>
                <form className="grid gap-4" onSubmit={submit}>
                    <Field label={t('trendPage.note_text')} htmlFor="note-text">
                        <Textarea id="note-text" value={text} maxLength={LONGEST} rows={3} autoFocus onChange={e => setText(e.target.value)} />
                    </Field>
                    <div className="grid gap-4 *:min-w-0 sm:grid-cols-2 [&_input]:min-w-0">
                        <Field label={t('trendPage.note_start')} htmlFor="note-start">
                            <Input id="note-start" type="datetime-local" step={1} value={start} onChange={e => setStart(e.target.value)} />
                        </Field>
                        <Field label={t('trendPage.note_end')} htmlFor="note-end" optional>
                            <Input id="note-end" type="datetime-local" step={1} value={end} onChange={e => setEnd(e.target.value)} />
                        </Field>
                    </div>
                    <Field label={t('trendPage.note_about')} htmlFor="note-tag">
                        <NativeSelect id="note-tag" className="w-full" value={tag} onChange={e => setTag(e.target.value)}>
                            <option value="">{t('trendPage.note_all')}</option>
                            {!known && <option value={String(draft.tagId)}>{`#${draft.tagId}`}</option>}
                            {pens.map(p => <option key={p.id} value={p.id}>{p.label}</option>)}
                        </NativeSelect>
                    </Field>
                    <FormError>{problem}</FormError>
                    <DialogFooter>
                        {draft.note && <Button type="button" variant="outline" className="sm:mr-auto" disabled={removing.isPending} onClick={() => void remove()}>{t('trendPage.note_delete')}</Button>}
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={saving.isPending}>{t('trendPage.note_save')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
