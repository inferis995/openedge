import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, Plus } from '@/components/icons';
import { customFieldsApi, type CustomEntityInfo } from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fieldLabel } from '@/lib/customFields';

/**
 * The starting sets an administrator adds with one click: nothing is added
 * by itself, a field the organization has already is never overwritten, and
 * every field added is an ordinary field to rename, change or delete.
 */
export function PresetsDialog({ open, onOpenChange, entities, existing }: {
    open: boolean;
    onOpenChange: (v: boolean) => void;
    entities: CustomEntityInfo[];
    /** "entity.key" of the fields the organization has (deleted ones too). */
    existing: Set<string>;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language || 'it';
    const en = lang.startsWith('en');
    const qc = useQueryClient();
    const { data: presets = [] } = useQuery({ queryKey: ['custom-field-presets'], queryFn: customFieldsApi.presets, enabled: open, staleTime: 3_600_000 });
    const apply = useMutation({
        mutationFn: (key: string) => customFieldsApi.applyPreset(key),
        onSuccess: (r) => {
            void qc.invalidateQueries({ queryKey: ['custom-fields'] });
            void qc.invalidateQueries({ queryKey: ['custom-fields-admin'] });
            void qc.invalidateQueries({ queryKey: ['custom-field-entities'] });
            showApiSuccess(t('customFields.presets.added', { count: r.created.length }),
                r.skipped.length ? t('customFields.presets.skipped', { count: r.skipped.length }) : undefined);
        },
        onError: (e) => showApiError(e, t('customFields.presets.failed')),
    });
    const entityName = (k: string) => {
        const e = entities.find((x) => x.key === k);
        return e ? (en ? e.name.en : e.name.it) : k;
    };
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-h-[90vh] max-w-3xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('customFields.presets.title')}</DialogTitle>
                    <DialogDescription>{t('customFields.presets.desc')}</DialogDescription>
                </DialogHeader>
                <ul className="grid gap-3 sm:grid-cols-2">
                    {presets.map((p) => {
                        const missing = p.fields.filter((f) => !existing.has(`${f.entity}.${f.key}`)).length;
                        return (
                            <li key={p.key} className="flex flex-col gap-3 rounded-lg border p-4" data-testid={`preset-${p.key}`}>
                                <div>
                                    <h3 className="font-semibold">{en ? p.name.en : p.name.it}</h3>
                                    <p className="text-sm text-muted-foreground">{en ? p.description.en : p.description.it}</p>
                                </div>
                                <ul className="flex-1 space-y-1 text-sm">
                                    {p.fields.map((f) => {
                                        const has = existing.has(`${f.entity}.${f.key}`);
                                        return (
                                            <li key={`${f.entity}.${f.key}`} className="flex items-baseline gap-2">
                                                {has ? <Check className="size-4 shrink-0 text-status-good" aria-label={t('customFields.presets.have')} />
                                                    : <span className="size-4 shrink-0" />}
                                                <span className={has ? 'text-muted-foreground' : ''}>{fieldLabel(f, lang)}</span>
                                                <span className="truncate text-xs text-muted-foreground">· {entityName(f.entity)} · {t(`customFields.type.${f.type}`)}</span>
                                            </li>
                                        );
                                    })}
                                </ul>
                                <Button size="sm" className="gap-1 self-start" disabled={missing === 0 || apply.isPending} onClick={() => apply.mutate(p.key)}>
                                    {missing === 0 ? <><Check className="size-4" aria-hidden /> {t('customFields.presets.all_there')}</>
                                        : <><Plus className="size-4" aria-hidden /> {t('customFields.presets.add', { count: missing })}</>}
                                </Button>
                            </li>
                        );
                    })}
                </ul>
            </DialogContent>
        </Dialog>
    );
}
