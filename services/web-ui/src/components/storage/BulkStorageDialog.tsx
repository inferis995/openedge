import { useId, useMemo, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import type { StorageMode, TagStorage } from '@/api/history';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { FormError } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { formatApiError } from '@/lib/api-error-handler';
import { previewOf } from '@/lib/storageBulk';
import { hasDeadband, hasTrendLine, storageErrors, storageWords, withMode, type StorageDraft } from '@/lib/storageSettings';
import { DeadbandField, LeastField, LineField, ModeField, MostField } from './fields';
import { useSaveStorage } from './useStorage';

/** Names in sight of a group; the others are counted. */
const NAMES = 3;

/** One setting: left as it is in each tag, until its box is ticked. */
function Setting({ on, onToggle, label, children }: { on: boolean; onToggle: (on: boolean) => void; label: string; children: ReactNode }) {
    const id = useId();
    return (
        <div className="grid gap-2 py-3">
            <label htmlFor={id} className="flex min-h-8 cursor-pointer items-center gap-3 text-sm font-medium max-sm:min-h-11">
                <Checkbox id={id} checked={on} onCheckedChange={(v) => onToggle(v === true)} />
                {label}
            </label>
            {on && <div className="sm:pl-7">{children}</div>}
        </div>
    );
}

/** Changes the storage of many tags together, showing before what becomes of them. */
export function BulkStorageDialog({ tags, defaultMaxS, onClose, onSaved }: {
    tags: TagStorage[];
    defaultMaxS: number;
    onClose: () => void;
    onSaved: () => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const [draft, setDraft] = useState<StorageDraft>({});
    const save = useSaveStorage();
    const set = (c: StorageDraft) => setDraft((d) => ({ ...d, ...c }));
    const leave = (f: keyof StorageDraft) => setDraft((d) => {
        const rest = { ...d };
        delete rest[f];
        return rest;
    });
    const preview = useMemo(() => previewOf(tags, draft, (v, tag) => storageWords(v, tag, defaultMaxS, lang, t)), [tags, draft, defaultMaxS, lang, t]);
    const errors = storageErrors(draft);
    // Left as it is, the interval of some tags may do and that of others not: the preview says which.
    if (draft.min_interval_ms === undefined) delete errors.min_interval_ms;
    const setMode = (m: StorageMode) => setDraft((d) => {
        const next = withMode(d, m);
        // Only what is stored when it changes has them.
        if (m !== 'change') {
            delete next.deadband;
            delete next.max_interval_s;
        }
        return next;
    });
    const leaveMode = () => setDraft((d) => {
        const rest = { ...d };
        delete rest.mode;
        // "Every reading" had put it at none by itself.
        if (d.mode === 'all') delete rest.min_interval_ms;
        return rest;
    });
    const byChange = draft.mode === undefined || draft.mode === 'change';
    const measures = tags.filter(hasDeadband);
    const units = new Set(measures.map((m) => m.unit));
    const count = preview.changed.length;
    const wrong = Object.keys(errors).length > 0;

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="max-w-2xl focus-visible:outline-none" onOpenAutoFocus={(e) => { e.preventDefault(); (e.currentTarget as HTMLElement).focus(); }}>
                <DialogHeader>
                    <DialogTitle>{t('historyStorage.bulk.title', { count: tags.length })}</DialogTitle>
                    <DialogDescription>{t('historyStorage.bulk.about')}</DialogDescription>
                </DialogHeader>
                <div className="divide-y border-y">
                    <Setting label={t('historyStorage.fields.store')} on={draft.historize !== undefined} onToggle={(on) => (on ? set({ historize: true }) : leave('historize'))}>
                        <Segmented value={draft.historize ? 'on' : 'off'} onValueChange={(v) => set({ historize: v === 'on' })} label={t('historyStorage.fields.store')} className="[&>button]:flex-none"
                            options={[{ value: 'on', label: t('historyStorage.bulk.store') }, { value: 'off', label: t('historyStorage.bulk.do_not_store') }]} />
                    </Setting>
                    <Setting label={t('historyStorage.fields.when')} on={draft.mode !== undefined} onToggle={(on) => (on ? setMode('change') : leaveMode())}>
                        <ModeField value={draft.mode} onChange={setMode} />
                    </Setting>
                    {byChange && measures.length > 0 && (
                        <Setting label={t('historyStorage.fields.deadband')} on={draft.deadband !== undefined} onToggle={(on) => (on ? set({ deadband: 0 }) : leave('deadband'))}>
                            <DeadbandField bare value={draft.deadband ?? 0} onChange={(deadband) => set({ deadband })} error={errors.deadband} unit={units.size === 1 ? [...units][0] : ''} />
                            {units.size > 1 && <p className="mt-1.5 text-xs text-muted-foreground">{t('historyStorage.bulk.units_differ')}</p>}
                        </Setting>
                    )}
                    {draft.mode !== 'all' && (
                        <Setting label={t(draft.mode === 'interval' ? 'historyStorage.fields.every' : 'historyStorage.fields.least')} on={draft.min_interval_ms !== undefined}
                            onToggle={(on) => (on ? set({ min_interval_ms: 1000 }) : leave('min_interval_ms'))}>
                            <LeastField bare value={draft.min_interval_ms ?? 0} onChange={(min_interval_ms) => set({ min_interval_ms })} interval={draft.mode === 'interval'} error={errors.min_interval_ms} />
                        </Setting>
                    )}
                    {byChange && (
                        <Setting label={t('historyStorage.fields.most')} on={draft.max_interval_s !== undefined} onToggle={(on) => (on ? set({ max_interval_s: null }) : leave('max_interval_s'))}>
                            <MostField bare value={draft.max_interval_s ?? null} onChange={(max_interval_s) => set({ max_interval_s })} defaultMaxS={defaultMaxS} error={errors.max_interval_s} />
                        </Setting>
                    )}
                    {tags.some(hasTrendLine) && (
                        <Setting label={t('historyStorage.fields.line')} on={draft.trend_line !== undefined} onToggle={(on) => (on ? set({ trend_line: 'auto' }) : leave('trend_line'))}>
                            <LineField bare value={draft.trend_line ?? 'auto'} onChange={(trend_line) => set({ trend_line })} />
                        </Setting>
                    )}
                </div>

                {!wrong && Object.keys(draft).length > 0 && (
                    <section aria-label={t('historyStorage.bulk.preview')} className="grid gap-2">
                        <h3 className="text-base font-semibold">{t('historyStorage.bulk.preview')}</h3>
                        <p className="text-sm text-muted-foreground" aria-live="polite">
                            {count === 0 ? t('historyStorage.bulk.nothing') : t('historyStorage.bulk.changes', { count })}
                            {count > 0 && preview.same > 0 && ` ${t('historyStorage.bulk.same', { count: preview.same })}`}
                        </p>
                        {count > 0 && (
                            <ul className="max-h-80 divide-y overflow-y-auto rounded-md border">
                                {preview.groups.map((g) => (
                                    <li key={g.key} className="grid gap-1 px-3 py-2 text-sm">
                                        <p className="break-words font-medium">
                                            {g.tags.slice(0, NAMES).map((x) => x.name).join(', ')}
                                            {g.tags.length > NAMES && ` ${t('historyStorage.bulk.others', { count: g.tags.length - NAMES })}`}
                                        </p>
                                        {g.before === g.after ? <p className="text-muted-foreground">{t(draft.trend_line === undefined ? 'historyStorage.bulk.no_effect' : 'historyStorage.bulk.line_only')}</p> : (
                                            <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5">
                                                <dt className="text-muted-foreground">{t('historyStorage.bulk.before')}</dt><dd className="text-muted-foreground">{g.before}</dd>
                                                <dt className="text-muted-foreground">{t('historyStorage.bulk.after')}</dt><dd>{g.after}</dd>
                                            </dl>
                                        )}
                                    </li>
                                ))}
                            </ul>
                        )}
                    </section>
                )}
                {!wrong && preview.errors.map(({ error, tags: of }) => (
                    <FormError key={error}>
                        {t(`historyStorage.bulk.error_${error}`, { count: of.length, names: of.slice(0, NAMES).map((x) => x.name).join(', ') })}
                    </FormError>
                ))}
                <FormError>{save.error && formatApiError(save.error).message}</FormError>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={count === 0 || wrong || preview.errors.length > 0 || save.isPending}
                        onClick={() => save.mutate({ tags: preview.changed, draft }, {
                            onSuccess: (n) => {
                                toast.success(t('historyStorage.page.saved', { count: n }));
                                onSaved();
                            },
                        })}>
                        {save.isPending ? t('historyStorage.page.saving') : t('historyStorage.bulk.submit', { count })}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
