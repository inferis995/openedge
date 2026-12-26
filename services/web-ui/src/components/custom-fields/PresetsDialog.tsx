import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { customFieldsApi, type CustomEntityInfo } from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { QueryState } from '@/components/ui/page-state';
import { cn } from '@/lib/utils';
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
    const presets = useQuery({ queryKey: ['custom-field-presets'], queryFn: customFieldsApi.presets, enabled: open, staleTime: 3_600_000 });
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
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('customFields.presets.title')}</DialogTitle>
                    <DialogDescription>{t('customFields.presets.desc')}</DialogDescription>
                </DialogHeader>
                <QueryState isLoading={presets.isLoading} error={presets.error} onRetry={() => void presets.refetch()}>
                    <ul className="divide-y border-t">
                        {(presets.data ?? []).map((p) => {
                            const missing = p.fields.filter((f) => !existing.has(`${f.entity}.${f.key}`)).length;
                            return (
                                <li key={p.key} className="space-y-3 py-5" data-testid={`preset-${p.key}`}>
                                    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
                                        <div className="min-w-0 flex-1 basis-64">
                                            <h3 className="font-semibold">{en ? p.name.en : p.name.it}</h3>
                                            <p className="text-sm text-muted-foreground">{en ? p.description.en : p.description.it}</p>
                                        </div>
                                        <Button variant="outline" disabled={missing === 0 || apply.isPending} onClick={() => apply.mutate(p.key)}>
                                            {missing === 0 ? t('customFields.presets.all_there') : t('customFields.presets.add', { count: missing })}
                                        </Button>
                                    </div>
                                    <ul className="text-sm">
                                        {p.fields.map((f) => {
                                            const has = existing.has(`${f.entity}.${f.key}`);
                                            return (
                                                <li key={`${f.entity}.${f.key}`} className="grid grid-cols-2 gap-x-4 py-1 sm:grid-cols-3">
                                                    <span className={cn(has ? 'text-muted-foreground' : 'font-medium', 'max-sm:row-span-2')}>{fieldLabel(f, lang)}</span>
                                                    <span className="text-muted-foreground">{entityName(f.entity)}</span>
                                                    <span className={cn('text-muted-foreground', !has && 'max-sm:hidden')}>{has ? t('customFields.presets.have') : t(`customFields.type.${f.type}`)}</span>
                                                </li>
                                            );
                                        })}
                                    </ul>
                                </li>
                            );
                        })}
                    </ul>
                </QueryState>
            </DialogContent>
        </Dialog>
    );
}
